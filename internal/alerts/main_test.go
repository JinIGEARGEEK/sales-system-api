package alerts_test

import (
	"os"
	"testing"
	"time"
)

// Production runs with TZ=Asia/Bangkok, and calendar-day checks read
// time.Local.
func TestMain(m *testing.M) {
	time.Local = time.FixedZone("ICT", 7*60*60)
	os.Exit(m.Run())
}
