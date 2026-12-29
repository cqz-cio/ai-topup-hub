package presentertest

import (
	"github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	"testing"
	"time"
)

func TestArrivalWindowAtSevenDays(t *testing.T) {
	start := time.Date(2026, 12, 18, 9, 47, 11, 0, time.FixedZone("Beijing", 8*60*60))
	end := start.Add(168 * time.Hour)
	zero := time.Time{}
	if presenter.ArrivalWindow(nil, start) != nil || presenter.ArrivalWindow(&zero, start) != nil {
		t.Fatal("missing timestamp")
	}
	for _, now := range []time.Time{start.Add(-1), end.UTC(), end.Add(time.Hour)} {
		if presenter.ArrivalWindow(&start, now) != nil {
			t.Fatal("unexpected badge", now)
		}
	}
	for _, now := range []time.Time{start, end.Add(-1).UTC()} {
		w := presenter.ArrivalWindow(&start, now)
		if w == nil || !w.EndsAt.Equal(end) || !w.ServerTime.Equal(now) {
			t.Fatal("missing or incorrect deadline", now)
		}
	}
}
