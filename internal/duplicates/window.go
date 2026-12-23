package duplicates

import "sync"

// stamp tells when a detector saw a key for the first time.
type stamp struct {
	at int64 // unix nanoseconds
	by *Detector
	in uint64 // the request, see window.requests
}

type seen struct {
	key uint64
	stamp
}

// window has the keys of the recent items of one or more detectors.
type window struct {
	mu    sync.Mutex
	keys  map[uint64]stamp
	queue []seen // keys in arrival order, from head
	head  int
	// requests counts the requests, to tell the items of one from others.
	requests uint64
	// held counts the keys of each detector.
	held map[*Detector]int
	// ex has the keys of other processes; nil without an exchange.
	ex *exchange
}

func newWindow() *window { return &window{keys: map[uint64]stamp{}, held: map[*Detector]int{}} }

// ShareWindow makes d use the window of o, so that it also finds the
// duplicates of the items of o. An analyzer has a detector for each
// partition, and the copies of an item can go to different partitions. Call
// it before d gets items.
func (d *Detector) ShareWindow(o *Detector) {
	o.mu.Lock()
	w := o.win
	o.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.win = w
}

// Forget removes the keys of d from its window. An analyzer that gives a
// partition back can get the same events again later: they are not
// duplicates of themselves.
func (d *Detector) Forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if x := d.win.ex; x != nil {
		// The partition stays: the items of the others can be copies of them.
		window := int64(d.Settings().Window.D())
		d.win.mu.Lock()
		for _, e := range d.win.queue[d.win.head:] {
			if e.by == d {
				x.addOther(Key{Key: e.key, At: e.at, Partition: d.partition}, window)
			}
		}
		d.win.mu.Unlock()
	}
	d.win.forget(d)
}

// add adds a new key; the caller has the lock.
func (w *window) add(key uint64, s stamp) {
	w.keys[key] = s
	w.queue = append(w.queue, seen{key, s})
	w.held[s.by]++
}

// expire forgets the keys older than before, and the oldest keys over
// maxItems: it returns how many of these. The caller has the lock.
func (w *window) expire(before int64, maxItems int) (early uint64) {
	for w.head < len(w.queue) {
		e := w.queue[w.head]
		full := len(w.keys) >= maxItems
		if e.at >= before && !full {
			break
		}
		if full && e.at >= before {
			early++
		}
		delete(w.keys, e.key)
		w.ex.closeItem(e.key)
		w.held[e.by]--
		w.head++
	}
	if w.head > len(w.queue)/2 {
		w.queue = append(w.queue[:0], w.queue[w.head:]...)
		w.head = 0
	}
	return early
}

// forget removes the keys of d.
func (w *window) forget(d *Detector) {
	w.mu.Lock()
	defer w.mu.Unlock()
	kept := make([]seen, 0, len(w.queue)-w.head)
	for _, e := range w.queue[w.head:] {
		if e.by == d {
			delete(w.keys, e.key)
			w.ex.closeItem(e.key)
		} else {
			kept = append(kept, e)
		}
	}
	w.queue, w.head = kept, 0
	delete(w.held, d)
}

// remembered is the number of keys of d.
func (w *window) remembered(d *Detector) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.held[d]
}
