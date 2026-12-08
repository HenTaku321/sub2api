package middleware

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	"github.com/gin-gonic/gin"
)

type trafficTestStore struct{ rows []traffic.Bucket }

func (s *trafficTestStore) Initialize(context.Context, string) (traffic.Metadata, error) {
	return traffic.Metadata{}, nil
}
func (s *trafficTestStore) Save(_ context.Context, _ string, rows []traffic.Bucket, _ bool) error {
	s.rows = rows
	return nil
}
func TestTrafficMiddlewareSSEAndBufferedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &trafficTestStore{}
	col := traffic.NewCollector(store, time.UTC)
	r := gin.New()
	r.Use(Traffic(col))
	r.POST("/stream", func(c *gin.Context) {
		b, err := io.ReadAll(c.Request.Body)
		if err != nil {
			t.Error(err)
			return
		}
		// Model resolution may replay a buffered body several times.
		c.Request.Body = io.NopCloser(bytes.NewReader(b))
		_, _ = io.Copy(io.Discard, c.Request.Body)
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString("data: 1\n\n")
		c.Writer.Flush()
		_, _ = c.Writer.Write([]byte("data: 2\n\n"))
		c.Writer.Flush()
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/stream", bytes.NewBufferString("request"))
	r.ServeHTTP(rec, req)
	if err := col.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !rec.Flushed || len(store.rows) != 1 || store.rows[0].ClientReceived != 7 || store.rows[0].ClientSent != 18 {
		t.Fatalf("stream counted incorrectly: %+v", store.rows)
	}
}
