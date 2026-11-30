package screen

import (
	"math/rand"
	"time"
)

// Tracker follows one screen's samples and reports how long the latest frame
// has gone unchanged. It is driven entirely by the timestamps it is given, so
// it is tested with a fake clock.
//
// The clock starts at the first sample: a screen that had already settled
// before anyone looked still has to be seen unchanged for the full duration,
// because nothing before the first sample is known about it.
type Tracker struct {
	hash    uint64
	since   time.Time
	started bool
	// Samples counts every observation; Changes counts the ones that differed
	// from the one before.
	Samples, Changes int
}

// Observe records a sample taken at now and returns how long the frame with
// this digest has been on screen, measured from the first sample that showed
// it. A change resets the measurement to zero.
func (t *Tracker) Observe(hash uint64, now time.Time) time.Duration {
	t.Samples++
	if !t.started || hash != t.hash {
		if t.started {
			t.Changes++
		}
		t.started, t.hash, t.since = true, hash, now
		return 0
	}
	return now.Sub(t.since)
}

// Since is when the current frame was first sampled (zero before any sample).
func (t *Tracker) Since() time.Time { return t.since }

// SampleInterval is the base spacing between captures for a stability
// window d: about five samples per window, never more often than every 200ms
// (each tmux sample is a capture-pane exec, and many agents may poll at once)
// and never sparser than every 500ms.
func SampleInterval(d time.Duration) time.Duration {
	iv := d / 5
	if iv < 200*time.Millisecond {
		iv = 200 * time.Millisecond
	}
	if iv > 500*time.Millisecond {
		iv = 500 * time.Millisecond
	}
	return iv
}

// Jitter spreads iv by up to ±20%. Sampling at a fixed period can alias with
// an animation that has the same period — a spinner whose cycle is exactly the
// sample interval looks frozen — and then the screen would be called stable
// while it is visibly moving. Irregular spacing makes that a coincidence that
// cannot repeat across a whole window.
func Jitter(iv time.Duration, r *rand.Rand) time.Duration {
	span := int64(iv) * 2 / 5
	if span <= 0 || r == nil {
		return iv
	}
	return iv - time.Duration(span/2) + time.Duration(r.Int63n(span+1))
}
