package duplicates

import (
	"slices"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Detectors in different processes cannot share a window. They exchange
// the keys of the items that they did not count as duplicates: TakeKeys
// gives the new ones, and AddKeys gets those of the others
// (docs/analyzer.md#duplicate-window). Of all copies of an item, the one
// that arrived first is not a duplicate. Thus each process can decide on
// its own about its copy, in any order of the exchange.

// Key is an item that a detector saw for the first time.
type Key struct {
	Key uint64
	// At is when the proxy received it, in unix nanoseconds.
	At int64
	// Partition is the partition of the item. The same key, time and
	// partition is the same item, not a copy.
	Partition int
}

// before reports whether k arrived before o; the partition decides when
// the times are equal.
func (k Key) before(o Key) bool { return k.At < o.At || k.At == o.At && k.Partition < o.Partition }

// exchange is the part of a window for the keys of other processes.
type exchange struct {
	// others has the first copy of each key that is not in the window.
	others map[uint64]Key
	// fresh are the keys to give to the others.
	fresh []Key
	// open are the items in the window that no earlier copy is known of.
	open map[uint64]openItem
}

// openItem is what the count of an item needs later.
type openItem struct {
	Key
	by     *Detector
	src    *Source // nil when the table was full
	signal model.Signal
	name   string
}

// maxName is the length that an open item keeps of its name: a log body
// can be large.
const maxName = 100

// Exchange starts the exchange of keys for the window of d. Call it before
// the first item.
func (d *Detector) Exchange() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.win.mu.Lock()
	defer d.win.mu.Unlock()
	d.win.ex = &exchange{others: map[uint64]Key{}, open: map[uint64]openItem{}}
}

// SetPartition tells d which partition its items are from.
func (d *Detector) SetPartition(p int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.partition = p
}

// TakeKeys returns the new keys since the last call, the newest max_items
// of them.
func (d *Detector) TakeKeys() []Key {
	limit := d.Settings().MaxItems
	d.mu.Lock()
	defer d.mu.Unlock()
	d.win.mu.Lock()
	defer d.win.mu.Unlock()
	ks := d.win.ex.fresh
	d.win.ex.fresh = nil
	return ks[max(len(ks)-limit, 0):]
}

// GiveBack returns keys that the caller could not hand over: the next
// TakeKeys has them again.
func (d *Detector) GiveBack(ks []Key) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.win.mu.Lock()
	defer d.win.mu.Unlock()
	d.win.ex.fresh = append(ks, d.win.ex.fresh...)
}

// AddKeys adds the keys of other processes to the window of d. An item of
// the window that arrived after its copy now counts as a duplicate. It
// returns the partitions with such an item.
func (d *Detector) AddKeys(ks []Key) (changed []int) {
	set := d.Settings()
	d.mu.Lock()
	w := d.win
	d.mu.Unlock()
	w.mu.Lock()
	var late []openItem
	for _, k := range ks {
		w.ex.addOther(k, int64(set.Window.D()))
		if it, ok := w.ex.open[k.Key]; ok && k.before(it.Key) && it.At-k.At <= int64(set.Window.D()) {
			delete(w.ex.open, k.Key)
			late = append(late, it)
		}
	}
	w.ex.trim(int64(set.Window.D()), set.MaxItems)
	w.mu.Unlock()
	for _, it := range late {
		it.by.countLate(it)
		if !slices.Contains(changed, it.Partition) {
			changed = append(changed, it.Partition)
		}
	}
	return changed
}

// countLate counts an item that was counted as no duplicate before.
func (d *Detector) countLate(it openItem) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.totals[it.signal]++
	if it.src != nil {
		it.src.Duplicates++
		it.src.Example = it.name
	}
}

// addOther keeps the first copy of a key. A copy that is more than the
// window later starts again, as in a window of one process.
func (x *exchange) addOther(k Key, window int64) {
	old, ok := x.others[k.Key]
	if !ok || k.At-old.At > window || (k.before(old) && old.At-k.At <= window) {
		x.others[k.Key] = k
	}
}

// copied reports whether another process has an earlier copy of k.
func (x *exchange) copied(k Key, window int64) bool {
	if x == nil {
		return false
	}
	o, ok := x.others[k.Key]
	return ok && o.before(k) && k.At-o.At <= window
}

// add notes an item that is new in the window.
func (x *exchange) add(k Key, by *Detector, src *Source, it item) {
	if x == nil {
		return
	}
	name := it.name
	if len(name) > maxName {
		name = strings.ToValidUTF8(name[:maxName], "")
	}
	x.fresh = append(x.fresh, k)
	x.open[k.Key] = openItem{Key: k, by: by, src: src, signal: it.signal, name: strings.Clone(name)}
}

// closeItem forgets an item that left the window.
func (x *exchange) closeItem(key uint64) {
	if x != nil {
		delete(x.open, key)
	}
}

// trim forgets the keys that are older than the window, counted from the
// newest one, and the oldest keys over maxItems.
func (x *exchange) trim(window int64, maxItems int) {
	if len(x.others) == 0 {
		return
	}
	at := make([]int64, 0, len(x.others))
	for _, k := range x.others {
		at = append(at, k.At)
	}
	slices.Sort(at)
	before := at[len(at)-1] - window
	if n := len(at) - maxItems; n > 0 {
		before = max(before, at[n])
	}
	for key, k := range x.others {
		if k.At < before {
			delete(x.others, key)
		}
	}
}
