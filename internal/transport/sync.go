package transport

import (
	"context"
	"time"
)

// syncCollector outlives an HTTP request whose transaction has already committed.
func (s *server) syncCollector() error {
	if s.collector == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.collector.Sync(ctx, s.db)
}
