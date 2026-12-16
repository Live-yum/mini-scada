// Diagnostic timing in private synthetic checkout, no scheduling changes.
package transport

import (
	"encoding/json"
	"io"
	"time"

	"github.com/gorilla/websocket"
)

type tickPhase struct {
	TickUS         int64 `json:"tickUs"`
	SelectedUS     int64 `json:"selectedUs"`
	ProjectStartUS int64 `json:"projectStartUs"`
	ProjectEndUS   int64 `json:"projectEndUs"`
	CompareEndUS   int64 `json:"compareEndUs"`
	Changed        int   `json:"changed"`
}
type tickWrite struct {
	StartUS         int64 `json:"startUs"`
	NextWriterEndUS int64 `json:"nextWriterEndUs"`
	EncodeStartUS   int64 `json:"encodeStartUs"`
	BodyStartUS     int64 `json:"bodyStartUs"`
	BodyEndUS       int64 `json:"bodyEndUs"`
	EncodeEndUS     int64 `json:"encodeEndUs"`
	CloseStartUS    int64 `json:"closeStartUs"`
	CloseEndUS      int64 `json:"closeEndUs"`
	Size            int   `json:"jsonBytes"`
	Calls           int   `json:"bodyCalls"`
}
type diagnosticBody struct {
	dest  io.Writer
	stamp *tickWrite
}

func (s diagnosticBody) Write(b []byte) (int, error) {
	if s.stamp.Calls == 0 {
		s.stamp.BodyStartUS = time.Now().UnixMicro()
	}
	s.stamp.Calls++
	n, err := s.dest.Write(b)
	s.stamp.BodyEndUS = time.Now().UnixMicro()
	s.stamp.Size += n
	return n, err
}

// Keep Gorilla's WriteJSON open/encode/close and error order; only bracket them.
func writeWithTickPhases(conn *websocket.Conn, obj any) (tickWrite, error) {
	w := tickWrite{StartUS: time.Now().UnixMicro()}
	dest, e := conn.NextWriter(websocket.TextMessage)
	w.NextWriterEndUS = time.Now().UnixMicro()
	if e != nil {
		return w, e
	}
	w.EncodeStartUS = time.Now().UnixMicro()
	e1 := json.NewEncoder(diagnosticBody{dest, &w}).Encode(obj)
	w.EncodeEndUS = time.Now().UnixMicro()
	w.CloseStartUS = time.Now().UnixMicro()
	e2 := dest.Close()
	w.CloseEndUS = time.Now().UnixMicro()
	if e1 != nil {
		return w, e1
	}
	return w, e2
}
