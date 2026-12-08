package middleware

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	"github.com/gin-gonic/gin"
)

// Traffic must precede body limits and any middleware that buffers the body.
// The embedded writer preserves Flush, Hijack, CloseNotify and HTTP/2 Push.
func Traffic(collector *traffic.Collector) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := traffic.WithCounter(traffic.NewRequest(c.Request.Context()), collector.Client())
		counter := traffic.FromContext(ctx)
		c.Request = c.Request.WithContext(ctx)
		c.Request.Body = traffic.ReadBody(c.Request.Body, counter.Receive)
		c.Writer = &trafficWriter{ResponseWriter: c.Writer, counter: counter}
		c.Next()
	}
}

type trafficWriter struct {
	gin.ResponseWriter
	counter traffic.Counter
}

func (w *trafficWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.counter.Send(n)
	return n, err
}
func (w *trafficWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	w.counter.Send(n)
	return n, err
}
