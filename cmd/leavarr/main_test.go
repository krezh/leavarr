package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/krezh/leavarr/internal/rules"
)

func TestRepeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		period, _ := rules.ParsePeriod("2h")
		start := time.Now()
		var calls []time.Duration
		go repeat(ctx, period.After, func() {
			calls = append(calls, time.Since(start))
			time.Sleep(10 * time.Minute)
		})
		time.Sleep(7 * time.Hour)
		cancel()
		time.Sleep(7 * time.Hour)
		synctest.Wait()
		if len(calls) != 3 || calls[0] != 2*time.Hour || calls[1] != 4*time.Hour || calls[2] != 6*time.Hour {
			t.Errorf("called after %v", calls)
		}
	})
}
