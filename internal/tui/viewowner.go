package tui

import "sync"

// One goroutine owns the view: the input loop. The draft, the conversation, the scroll and the
// notices are written there, between keystrokes, and so are the frames painted from them.
//
// The things that happen beside the loop - the terminal being resized, a pull request's CI ending,
// a newer release being found, a notice's time running out - used to paint from their own
// goroutines, reading the draft while the loop was typing into it. Now they POST what they have to
// do, and the loop runs it where it reads its next key (see readByteOrCancel, readKey, readLine and
// awaitRun).

// viewPosts is the queue of work handed to the loop. A queue rather than a channel of work so that
// posting never blocks: a timer that fires after the loop has gone must not hang on it.
type viewPosts struct {
	mu   sync.Mutex
	wake chan struct{}
	work []func()
}

// ownView makes the input loop the owner of the view from now on: what is posted waits for it.
// It is called by Run before anything that posts is started. Before it, and in tests that drive a
// piece of the interface without its loop, post runs the work at once.
func (t *TUI) ownView() {
	t.posts.mu.Lock()
	defer t.posts.mu.Unlock()
	if t.posts.wake == nil {
		t.posts.wake = make(chan struct{}, 1)
	}
}

// post hands f to the input loop. It never blocks.
func (t *TUI) post(f func()) {
	p := &t.posts
	p.mu.Lock()
	if p.wake == nil {
		p.mu.Unlock()
		f()
		return
	}
	p.work = append(p.work, f)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
		// The loop has already been woken, and it takes the whole queue when it wakes.
	}
}

// woken is the channel the loop waits on beside its key, nil (never ready) when nothing posts.
func (t *TUI) woken() <-chan struct{} {
	t.posts.mu.Lock()
	defer t.posts.mu.Unlock()
	return t.posts.wake
}

// applyPosted runs what was posted, in order, on the loop, as one frame.
func (t *TUI) applyPosted() {
	t.posts.mu.Lock()
	work := t.posts.work
	t.posts.work = nil
	t.posts.mu.Unlock()
	t.coalesce(func() {
		for _, f := range work {
			f()
		}
	})
}
