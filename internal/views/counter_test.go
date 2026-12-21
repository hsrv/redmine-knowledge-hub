package views

import (
	"testing"
	"time"
)

func TestViewMilestoneTriggeredOnceAt100(t *testing.T) {
	c := NewCounter("", map[int]int{1001: 99})
	now := time.Now().UTC()

	// 100th unique view crosses milestone 100
	cnt, ms := c.Record(1001, "userA", now)
	if cnt != 100 || ms != 100 {
		t.Fatalf("expected (100, 100), got (%d, %d)", cnt, ms)
	}

	// Same user same day -> no increment, no duplicate milestone
	cnt2, ms2 := c.Record(1001, "userA", now)
	if cnt2 != 100 || ms2 != 0 {
		t.Fatalf("expected (100, 0), got (%d, %d)", cnt2, ms2)
	}

	// 101st view -> increments, no duplicate 100 milestone
	cnt3, ms3 := c.Record(1001, "userB", now)
	if cnt3 != 101 || ms3 != 0 {
		t.Fatalf("expected (101, 0), got (%d, %d)", cnt3, ms3)
	}
}
