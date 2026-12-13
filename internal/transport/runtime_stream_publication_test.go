package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func publicationHTTP(t *testing.T, h viewHarness, screenID, action string, revision int) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{"expectedVersion": revision, "confirmWarnings": true})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, h.base+"/api/v1/screens/"+screenID+"/"+action, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", h.base)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", "csrf")
	request.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	return response.StatusCode
}

func assertStreamPong(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if err := conn.WriteJSON(map[string]any{"op": "ping", "requestId": "still-live"}); err != nil {
		t.Fatalf("unrelated stream was closed: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var message map[string]any
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatalf("unrelated stream cannot reply: %v", err)
		}
		if message["op"] == "pong" && message["requestId"] == "still-live" {
			return
		}
	}
}

func TestRuntimeStreamHTTPPublicationClosesBeforeSuccess(t *testing.T) {
	for _, action := range []string{"publish", "unpublish"} {
		t.Run(action, func(t *testing.T) {
			h := newViewHarness(t)
			const slug = "publication-target"
			screenID, revision := h.publishTestScreen("发布即时失效", slug)
			_, version := h.bindPoint(screenID)
			_, _ = h.publishTestScreen("无关画面", "publication-other")
			var otherVersion string
			if err := h.s.db.QueryRow(`SELECT published_version_id FROM screens WHERE slug='publication-other'`).Scan(&otherVersion); err != nil {
				t.Fatal(err)
			}
			if action == "publish" {
				saved := h.do("PUT", "/api/v1/screens/"+screenID+"/draft", map[string]any{"expectedVersion": revision, "scene": json.RawMessage(viewTestScene)}, true)
				if saved.Code != http.StatusOK {
					t.Fatalf("draft: %d %s", saved.Code, saved.Body)
				}
				revision++
			}
			issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
			if issued.Code != http.StatusOK {
				t.Fatalf("issue: %d %s", issued.Code, issued.Body)
			}
			var token struct{ ID, Token string }
			h.data(issued, &token)
			exchanged := h.do("POST", "/api/v1/runtime/"+slug+"/exchange", map[string]any{"token": token.Token}, false)
			if exchanged.Code != http.StatusOK {
				t.Fatalf("exchange: %d %s", exchanged.Code, exchanged.Body)
			}
			admin := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+version, "session=token")
			defer admin.Close()
			readStreamSnapshot(t, admin)
			viewer := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+version, exchanged.Result().Cookies()[0].String())
			defer viewer.Close()
			readStreamSnapshot(t, viewer)
			other := h.dialStream("/api/v1/runtime/publication-other/stream?version="+otherVersion, "session=token")
			defer other.Close()
			readStreamSnapshot(t, other)
			general := h.dialStream("/api/v1/value-stream", "session=token")
			defer general.Close()
			assertStreamPong(t, general)

			var targetConnections []*websocket.Conn
			h.s.streams.Range(func(_, value any) bool {
				stream := value.(activeStream)
				if stream.runtimeScreenID == screenID {
					targetConnections = append(targetConnections, stream.conn)
				}
				return true
			})
			if len(targetConnections) != 2 {
				t.Fatalf("want both authorized target viewers registered, got %d", len(targetConnections))
			}
			// A rejected optimistic-concurrency update must leave every stream
			// alive. Only a committed publication invokes the retirement hook.
			if status := publicationHTTP(t, h, screenID, action, revision+100); status != http.StatusConflict {
				t.Fatalf("conflicting %s status: %d", action, status)
			}
			assertStreamPong(t, admin)
			assertStreamPong(t, viewer)
			if status := publicationHTTP(t, h, screenID, action, revision); status != http.StatusOK {
				t.Fatalf("%s status: %d", action, status)
			}
			// No poll or generous timing allowance: by the time HTTP success is
			// received, the server's underlying connections must already be
			// closed. A zero-byte write cannot add a WebSocket data frame.
			for _, connection := range targetConnections {
				if _, err := connection.UnderlyingConn().Write(nil); !errors.Is(err, net.ErrClosed) {
					t.Fatalf("%s returned success while an old runtime socket was open: %v", action, err)
				}
			}
			assertStreamPong(t, other)
			assertStreamPong(t, general)
		})
	}
}

// The publication callback can run after the old binding list was read but
// before registration. Both admin and view sessions must re-check the current
// publication, so a new connection cannot miss the callback and leak a snapshot.
func TestRuntimeStreamPublicationDuringUpgradeReleasesNoSnapshot(t *testing.T) {
	for _, action := range []string{"publish", "unpublish"} {
		t.Run(action, func(t *testing.T) {
			h := newViewHarness(t)
			const slug = "publication-upgrade"
			screenID, revision := h.publishTestScreen("注册时切换发布", slug)
			_, version := h.bindPoint(screenID)
			if action == "publish" {
				result := h.do("PUT", "/api/v1/screens/"+screenID+"/draft", map[string]any{"expectedVersion": revision, "scene": json.RawMessage(viewTestScene)}, true)
				if result.Code != http.StatusOK {
					t.Fatalf("draft: %d %s", result.Code, result.Body)
				}
				revision++
			}
			mutated := make(chan bool, 1)
			router := gin.New()
			router.GET("/api/v1/runtime/:slug/stream", h.s.viewAuth, func(c *gin.Context) {
				c.Writer = &mutationBeforeUpgradeWriter{ResponseWriter: c.Writer, mutate: func() error {
					result := h.do("POST", "/api/v1/screens/"+screenID+"/"+action, map[string]any{"expectedVersion": revision, "confirmWarnings": true}, true)
					mutated <- result.Code == http.StatusOK
					if result.Code != http.StatusOK {
						return &revokeStatusError{status: result.Code}
					}
					return nil
				}}
				c.Next()
			}, h.s.runtimeStream)
			racing := httptest.NewServer(router)
			defer racing.Close()
			url := "ws" + strings.TrimPrefix(racing.URL, "http") + "/api/v1/runtime/" + slug + "/stream?version=" + version
			conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": []string{racing.URL}, "Cookie": []string{"session=token"}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			var frame map[string]any
			if err := conn.ReadJSON(&frame); err == nil {
				t.Fatalf("obsolete publication released a first frame after %s: %v", action, frame)
			} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatalf("obsolete connection remained open: %v", err)
			}
			select {
			case success := <-mutated:
				if !success {
					t.Fatal("publication mutation failed")
				}
			default:
				t.Fatal("mutation did not occur in the upgrade window")
			}
		})
	}
}
