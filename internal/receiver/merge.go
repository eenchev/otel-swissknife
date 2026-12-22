package receiver

import (
	"slices"
	"strings"
)

// Merge joins the states of the receivers of many proxies, by kind. A
// receiver runs when it runs on all proxies that have it, and the error is
// the first one.
func Merge(lists ...[]Status) []Status {
	out := []Status{}
	for _, list := range lists {
		for _, s := range list {
			i := slices.IndexFunc(out, func(o Status) bool { return o.Kind == s.Kind })
			if i < 0 {
				out = append(out, s)
				continue
			}
			o := &out[i]
			if !o.used() {
				*o = s
				continue
			}
			if !s.used() {
				continue
			}
			o.Running = o.Running && s.Running
			if o.Error == "" {
				o.Error = s.Error
			}
			o.Address = addAddress(o.Address, s.Address)
			if s.Since != nil && (o.Since == nil || s.Since.After(*o.Since)) {
				o.Since = s.Since
			}
		}
	}
	return out
}

// used tells whether the config has the receiver.
func (s *Status) used() bool { return s.Config.Listen != "" || s.Kafka != nil }

// addAddress adds addr to a list of addresses, one time: each proxy can
// have its own.
func addAddress(list, addr string) string {
	const sep = ", "
	switch {
	case addr == "" || slices.Contains(strings.Split(list, sep), addr):
		return list
	case list == "":
		return addr
	}
	return list + sep + addr
}
