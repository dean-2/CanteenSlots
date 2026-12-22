package auth

import (
	"testing"
	"time"
)

func TestAuthWindow(t *testing.T) {
	var l Limit
	now := time.Now()
	for i := 0; i < 10; i++ {
		if l.reserve(now.Add(time.Duration(i)*time.Second)) != 0 {
			t.Fatal("early rejection")
		}
	}
	if l.reserve(now.Add(59*time.Second)) != time.Second || l.reserve(now.Add(time.Minute)) != 0 || l.reserve(now.Add(time.Minute)) != time.Second {
		t.Fatal("rolling expiry")
	}
}
