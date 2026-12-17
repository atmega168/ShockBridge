package engine

import (
	"math"
	"time"
)

// Bucket is a device's shock dose budget: a leaky bucket that fills with
// %-seconds of shock and drains at the cooldown rate.
type Bucket struct {
	Budget float64 // most the used dose may reach, %-seconds
	Rate   float64 // drain, %-seconds per second
	used   float64
	at     time.Time
}

// Used returns the used dose at now, after draining.
func (b *Bucket) Used(now time.Time) float64 {
	b.drain(now)
	return b.used
}

// Free returns how much dose is left at now.
func (b *Bucket) Free(now time.Time) float64 {
	return math.Max(0, b.Budget-b.Used(now))
}

// Take adds up to want %-seconds and returns how much fit.
func (b *Bucket) Take(now time.Time, want float64) float64 {
	b.drain(now)
	got := math.Min(want, math.Max(0, b.Budget-b.used))
	b.used += got
	return got
}

// Restore sets the used dose as of a saved time, so restarts keep the budget.
func (b *Bucket) Restore(used float64, at time.Time) { b.used, b.at = used, at }

func (b *Bucket) drain(now time.Time) {
	if !b.at.IsZero() && now.After(b.at) {
		b.used = math.Max(0, b.used-b.Rate*now.Sub(b.at).Seconds())
	}
	b.at = now
}
