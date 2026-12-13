package transport

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/historian"
)

func TestHistoryFailureStatusIsCategorizedAndRedacted(t *testing.T) {
	db := testStatusDB(t)
	defer db.Close()
	h := &historyRuntime{}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: password=secret", historian.ErrQueueRead), "queue_read"},
		{fmt.Errorf("%w: password=secret", historian.ErrSinkWrite), "sink_write"},
		{fmt.Errorf("%w: password=secret", historian.ErrQueueAck), "queue_ack"},
		{errors.New("password=secret"), "other"},
	} {
		if got := h.recordWriteFailure(tc.err); got != tc.want {
			t.Fatalf("category: %s", got)
		}
		failure := h.lastFailure()
		if failure == nil || failure.At.IsZero() || failure.Category != tc.want {
			t.Fatalf("failure: %+v", failure)
		}
	}
	h.recordWriteFailure(fmt.Errorf("%w: user:secret@server", historian.ErrSinkWrite))
	router := gin.New()
	router.GET("/settings", (&server{db: db, history: h}).systemSettings)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/settings", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"category":"sink_write"`) || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "server") {
		t.Fatalf("response: %d %s", w.Code, w.Body)
	}
}
