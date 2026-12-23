package steer

// Outcome is what became of a message sent to a turn in flight through a gateway. The gateway does
// something with every message it receives, so "the turn did not take it" is not one answer but
// three, and a client that sends the message again after the first two runs it twice.
type Outcome int

const (
	// Failed: the gateway refused the message or never confirmed it.
	Failed Outcome = iota
	// Taken: the turn in flight reads it now.
	Taken
	// Queued: the gateway kept it and runs it when the turn in flight ends.
	Queued
	// Started: nothing was running any more, so it started a turn of its own.
	Started
)
