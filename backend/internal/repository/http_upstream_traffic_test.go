package repository

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
)

type trafficTransportStore struct{ rows []traffic.Bucket }

func (s *trafficTransportStore) Initialize(context.Context, string) (traffic.Metadata, error) {
	return traffic.Metadata{}, nil
}
func (s *trafficTransportStore) Save(_ context.Context, _ string, rows []traffic.Bucket, _ bool) error {
	s.rows = rows
	return nil
}

type trafficRoundTripFunc func(*http.Request) (*http.Response, error)

func (f trafficRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTrafficUpstreamCompressionAndLocalReplay(t *testing.T) {
	store := &trafficTransportStore{}
	collector := traffic.NewCollector(store, time.UTC)
	svc := newGzipTestService("example.com")
	svc.traffic = collector
	var sent int64
	responseText := strings.Repeat("response", 1000)
	client := &http.Client{Transport: trafficRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		_ = r.Body.Close()
		sent += int64(len(body))
		if r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("request must be compressed")
		}
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(responseText))
		_ = zw.Close()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Encoding": []string{"gzip"}}, Body: io.NopCloser(bytes.NewReader(buf.Bytes())), Request: r}, nil
	})}
	client = svc.httpClientWithGzip(svc.httpClientWithTraffic(client))
	req := newGzipJSONRequest(t, "example.com", gzipRepeatableJSON())
	req = req.WithContext(traffic.WithCounter(req.Context(), collector.Upstream(7)))
	resp, err := doUpstreamRequest(client, req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if string(body) != responseText {
		t.Fatal("response was not decoded")
	}
	// Error inspection and provider conversions reread buffers without network IO.
	resp.Body = io.NopCloser(bytes.NewReader(body))
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 1 || store.rows[0].UpstreamSent != sent || store.rows[0].UpstreamReceived != int64(len(responseText)) {
		t.Fatalf("compression/replay counters %+v, sent %d", store.rows, sent)
	}
	if sent >= int64(len(gzipRepeatableJSON())) {
		t.Fatal("gzip preview must not inflate send count")
	}
}
