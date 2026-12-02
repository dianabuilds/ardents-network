package channel

// An ordinary lane charges buffered bytes as they arrive. A funded lane
// keeps the same pre-admitted storage until it returns its reservation.
// Session.mu serializes both forms and checks capacity before each append.
type laneInput struct {
	buffer      []byte // Ordinary lane only.
	storage     []byte // Funded ring only.
	head, count int
	reading     bool // The sole physical reader holds part of the free tail.
}

func (q *laneInput) size() int { return len(q.buffer) + q.count }

// A newly funded child may already have ordinary input waiting for its reader.
func (q *laneInput) reserve(storage []byte) {
	q.count = copy(storage, q.buffer)
	q.storage = storage
	q.buffer = nil
}

// borrowTail lends a contiguous free span to the sole physical reader. It
// does not extend the readable queue. Concurrent consumption changes head and
// count together, leaving the position of the free tail unchanged.
func (q *laneInput) borrowTail(size int) []byte {
	if q.storage == nil || size > len(q.storage)-q.count {
		return nil
	}
	tail := (q.head + q.count) % len(q.storage)
	if size > len(q.storage)-tail {
		// A wrapped body keeps the existing one-read path and is copied into
		// the ring by append after the same validation and accounting.
		return nil
	}
	q.reading = true
	return q.storage[tail : tail+size : tail+size]
}

// append takes ownership of the decoder's freshly allocated frame body.
func (q *laneInput) append(body []byte) {
	if q.storage == nil {
		if len(q.buffer) == 0 {
			q.buffer = body
			return
		}
		q.buffer = append(q.buffer, body...)
		return
	}
	tail := (q.head + q.count) % len(q.storage)
	first := copy(q.storage[tail:], body)
	copy(q.storage, body[first:])
	q.count += len(body)
}

func (q *laneInput) read(destination []byte) int {
	if q.storage == nil {
		n := copy(destination, q.buffer)
		q.buffer = q.buffer[n:]
		if len(q.buffer) == 0 {
			q.buffer = nil
		}
		return n
	}
	n := min(len(destination), q.count)
	first := copy(destination[:n], q.storage[q.head:])
	copy(destination[first:n], q.storage)
	q.head = (q.head + n) % len(q.storage)
	q.count -= n
	return n
}
