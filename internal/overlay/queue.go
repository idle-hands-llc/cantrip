package overlay

import "sync"

// Queue gives the daemon a nonblocking Sender while preserving delivery order.
// Keep an idle barrier before the latest active frame even under backpressure.
// Intermediate frames and entire superseded sessions need not be replayed.
type Queue struct {
	sender Sender
	mu     sync.Mutex
	idle   *Message
	active *Message
	closed bool
	wake   chan struct{}
	done   chan struct{}
}

func NewQueue(sender Sender) *Queue {
	q := &Queue{sender: sender, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go q.run()
	return q
}

func (q *Queue) Send(msg Message) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if msg.artifact != nil {
		msg.artifact.Retain()
	}
	if msg.State == "idle" {
		releaseFrame(q.active)
		releaseFrame(q.idle)
		q.active, q.idle = nil, &msg
	} else {
		releaseFrame(q.active)
		q.active = &msg
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Close drains pending delivery, including terminal idle, before returning.
func (q *Queue) Close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.wake)
	}
	q.mu.Unlock()
	<-q.done
}

func (q *Queue) run() {
	defer close(q.done)
	for range q.wake {
		for {
			q.mu.Lock()
			msg := q.idle
			if msg != nil {
				q.idle = nil
			} else {
				msg, q.active = q.active, nil
			}
			q.mu.Unlock()
			if msg == nil {
				break
			}
			q.sender.Send(*msg)
			releaseFrame(msg)
		}
	}
}

func releaseFrame(msg *Message) {
	if msg != nil && msg.artifact != nil {
		_ = msg.artifact.Close()
	}
}
