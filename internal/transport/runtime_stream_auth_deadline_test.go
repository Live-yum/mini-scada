package transport

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// A credential can expire while a WebSocket is already open. In particular,
// neither a client resync nor a new collector sample may release data during the
// old interval between that deadline and the next 15-second auth heartbeat.
func TestRuntimeStreamStopsAtCredentialDeadline(t *testing.T) {
	for _, credential := range []string{"admin-session", "view-session", "view-token"} {
		t.Run(credential, func(t *testing.T) {
			h := newViewHarness(t)
			const slug = "deadline-stream"
			screenID, _ := h.publishTestScreen("流凭据到期", slug)
			pointID, version := h.bindPoint(screenID)
			cookie := "session=token"
			var tokenID, viewSecret string
			if credential != "admin-session" {
				issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
				if issued.Code != http.StatusOK {
					t.Fatalf("issue: %d %s", issued.Code, issued.Body)
				}
				var token struct{ ID, Token string }
				h.data(issued, &token)
				tokenID = token.ID
				exchanged := h.do("POST", "/api/v1/runtime/"+slug+"/exchange", map[string]any{"token": token.Token}, false)
				if exchanged.Code != http.StatusOK {
					t.Fatalf("exchange: %d %s", exchanged.Code, exchanged.Body)
				}
				view := exchanged.Result().Cookies()[0]
				viewSecret, cookie = view.Value, view.String()
			}
			deadline := now() + 1500
			var err error
			switch credential {
			case "admin-session":
				_, err = h.s.db.Exec(`UPDATE sessions SET expires_ms=? WHERE token_hash=?`, deadline, hash("token"))
			case "view-session":
				_, err = h.s.db.Exec(`UPDATE view_sessions SET expires_ms=? WHERE token_hash=?`, deadline, hash(viewSecret))
			case "view-token":
				// Leave the exchanged session alive longer to ensure the token's
				// earlier deadline, not only vs.expires_ms, is enforced.
				_, err = h.s.db.Exec(`UPDATE view_tokens SET expires_ms=? WHERE id=?`, deadline, tokenID)
			}
			if err != nil {
				t.Fatal(err)
			}
			conn := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+version, cookie)
			defer conn.Close()
			initial := readStreamSnapshot(t, conn)
			if initial[pointID].Quality != "unknown" {
				t.Fatalf("unexpected initial sample: %+v", initial[pointID])
			}
			// No updates are made before expiry, so a data frame carrying the
			// marker below cannot be an authorized frame buffered in transit.
			timer := time.NewTimer(time.Until(time.UnixMilli(deadline).Add(40 * time.Millisecond)))
			<-timer.C
			h.s.mu.Lock()
			h.s.values[pointID] = gin.H{"pointId": pointID, "value": 424242, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
			h.s.mu.Unlock()
			_ = conn.WriteJSON(map[string]any{"op": "resync", "requestId": "after-deadline"})
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			var message map[string]any
			err = conn.ReadJSON(&message)
			if err == nil {
				t.Fatalf("expired credential received a frame: %v", message)
			}
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatalf("stream was not closed at its credential deadline: %v", err)
			}
		})
	}
}

// Reproduce the authentication/registration race without timing sleeps: the
// normal viewAuth middleware accepts a credential, then a downstream middleware
// revokes it and closes all *currently registered* streams before runtimeStream
// gets to register this new connection. No initial snapshot may escape.
func TestRuntimeStreamRechecksAuthorizationAfterRegistration(t *testing.T) {
	for _, credential := range []string{"admin-session", "view-token"} {
		t.Run(credential, func(t *testing.T) {
			h := newViewHarness(t)
			const slug = "registration-race"
			screenID, _ := h.publishTestScreen("注册时撤销", slug)
			_, version := h.bindPoint(screenID)
			cookie, tokenID := "session=token", ""
			if credential == "view-token" {
				issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
				if issued.Code != http.StatusOK {
					t.Fatalf("issue: %d %s", issued.Code, issued.Body)
				}
				var token struct{ ID, Token string }
				h.data(issued, &token)
				tokenID = token.ID
				exchanged := h.do("POST", "/api/v1/runtime/"+slug+"/exchange", map[string]any{"token": token.Token}, false)
				if exchanged.Code != http.StatusOK {
					t.Fatalf("exchange: %d %s", exchanged.Code, exchanged.Body)
				}
				cookie = exchanged.Result().Cookies()[0].String()
			}
			revoked := make(chan error, 1)
			router := gin.New()
			router.GET("/api/v1/runtime/:slug/stream", h.s.viewAuth, func(c *gin.Context) {
				c.Writer = &mutationBeforeUpgradeWriter{ResponseWriter: c.Writer, mutate: func() error {
					var err error
					if credential == "admin-session" {
						_, err = h.s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, hash("token"))
						h.s.closeStreams(hash("token"))
					} else {
						result := h.do("DELETE", "/api/v1/screens/"+screenID+"/tokens/"+tokenID, nil, true)
						if result.Code != http.StatusOK {
							err = &revokeStatusError{status: result.Code}
						}
					}
					revoked <- err
					return err
				}}
				c.Next()
			}, h.s.runtimeStream)
			racing := httptest.NewServer(router)
			defer racing.Close()
			url := "ws" + strings.TrimPrefix(racing.URL, "http") + "/api/v1/runtime/" + slug + "/stream?version=" + version
			conn, response, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": []string{racing.URL}, "Cookie": []string{cookie}})
			if err != nil {
				if response == nil || response.StatusCode != http.StatusUnauthorized {
					t.Fatalf("dial: %v response %v", err, response)
				}
			} else {
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				var frame map[string]any
				if readErr := conn.ReadJSON(&frame); readErr == nil {
					t.Fatalf("revoked credential received initial frame: %v", frame)
				} else if timeout, ok := readErr.(net.Error); ok && timeout.Timeout() {
					t.Fatalf("revoked connection remained open: %v", readErr)
				}
			}
			select {
			case err := <-revoked:
				if err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatal("race precondition: credential was not revoked after initial authentication")
			}
		})
	}
}

type revokeStatusError struct{ status int }

func (e *revokeStatusError) Error() string { return http.StatusText(e.status) }

// Hijack occurs after the runtime handler read the published bindings but
// before it registers the WebSocket. This puts the mutation in the actual race
// window without a test hook or sleep in production code.
type mutationBeforeUpgradeWriter struct {
	gin.ResponseWriter
	mutate func() error
}

func (w *mutationBeforeUpgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if err := w.mutate(); err != nil {
		return nil, nil, err
	}
	return w.ResponseWriter.Hijack()
}
