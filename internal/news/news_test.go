package news

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSince(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`<rss><channel><title>x</title>
<item><title>older new</title><link>l1</link><pubDate>Tue, 08 Dec 2026 15:42:33 +0000</pubDate></item>
<item><title>newest &#x9b;31m</title><link>l2</link><pubDate>Sun, 20 Dec 2026 00:00:00 GMT</pubDate></item>
<item><title>seen</title><link>l3</link><pubDate>Mon, 02 Nov 2026 00:00:00 +0000</pubDate></item>
</channel></rss>`)) //nolint:errcheck
	}))
	defer ok.Close()
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()
	old := Feeds
	Feeds = []Feed{{"A", ok.URL}, {"B", bad.URL}}
	defer func() { Feeds = old }()

	items, err := Since(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err == nil {
		t.Error("the failing feed should be reported")
	}
	if len(items) != 2 || items[0].Title != "newest 31m" || items[1].Title != "older new" {
		t.Errorf("unexpected items: %+v", items)
	}
}
