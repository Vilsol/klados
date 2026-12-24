package celenv

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		0: "just now", 59 * time.Second: "just now", time.Minute: "1 minute ago", 59*time.Minute + 59*time.Second: "59 minutes ago",
		time.Hour: "1 hour ago", 47 * time.Hour: "47 hours ago", 48 * time.Hour: "2 days ago", 90 * 24 * time.Hour: "3 months ago", 800 * 24 * time.Hour: "2 years ago",
		-30 * time.Second: "in less than a minute", -5 * time.Minute: "in 5 minutes", -72 * time.Hour: "in 3 days",
	} {
		testza.AssertEqual(t, want, Ago(now.Add(-d), now))
	}
}
