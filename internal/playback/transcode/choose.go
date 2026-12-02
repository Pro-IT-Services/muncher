package transcode

import (
	"sort"

	"muncher/internal/playback/decision"
)

// Policy is how the admin wants the devices used.
type Policy struct {
	// Backend is "auto" (every way that works), "none" (the processor only)
	// or one backend to use alone.
	Backend string
	// Order lists device ids to try first, in this order; devices not in
	// it follow in the automatic order.
	Order []string
	// Off are device ids not to use.
	Off map[string]bool
	// Limit is the most streams a device converts at once (0: no limit).
	Limit map[string]int
}

var vendorRank = map[string]int{"nvidia": 0, "intel": 1, "amd": 2, "apple": 3}

// Ranked returns the devices in the order they are tried: the admin's order
// first, then automatically: cards before built-in graphics, faster before
// slower.
func (d *Detection) Ranked(order []string) []DeviceStatus {
	if d == nil {
		return nil
	}
	pos := map[string]int{}
	for i, id := range order {
		if _, dup := pos[id]; !dup {
			pos[id] = i
		}
	}
	list := append([]DeviceStatus(nil), d.Devices...)
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		pa, oka := pos[a.ID]
		pb, okb := pos[b.ID]
		switch {
		case oka && okb:
			return pa < pb
		case oka != okb:
			return oka
		case a.BuiltIn != b.BuiltIn:
			return !a.BuiltIn
		case bestFPS(a) != bestFPS(b):
			return bestFPS(a) > bestFPS(b)
		default:
			return vendorRank[a.Vendor] < vendorRank[b.Vendor]
		}
	})
	return list
}

func bestFPS(d DeviceStatus) float64 {
	var best float64
	for _, r := range d.Results {
		if r.Encode && r.FPS > best {
			best = r.FPS
		}
	}
	return best
}

// Options are the ways to convert that work and the admin allows, best
// first; the processor is not among them.
func (d *Detection) Options(p Policy) []Hardware {
	if d == nil || p.Backend == "none" {
		return nil
	}
	var out []Hardware
	for _, dev := range d.Ranked(p.Order) {
		if p.Off[dev.ID] {
			continue
		}
		for _, r := range dev.Results {
			if !r.Encode || (p.Backend != "" && p.Backend != "auto" && p.Backend != string(r.Backend)) {
				continue
			}
			out = append(out, hardwareOf(dev.Device, r))
		}
	}
	return out
}

// Pick orders the options for one source video: first the devices that
// decode it as well as encode, then those that only encode (the processor
// decodes), and the processor last. For HDR, devices that also turn it into
// SDR themselves come first in each group. A device already converting its
// limit of streams is left out. The first is used; the rest are tried in
// turn if it fails.
func Pick(opts []Hardware, v *decision.Video, p Policy, using func(deviceID string) int) []Hardware {
	full := func(h Hardware) bool {
		n := p.Limit[h.DeviceID]
		return n > 0 && using != nil && using(h.DeviceID) >= n
	}
	var both, encodeOnly []Hardware
	for _, h := range opts {
		if full(h) {
			continue
		}
		if v != nil && canDecode(h, v) {
			both = append(both, h)
		} else {
			encodeOnly = append(encodeOnly, h)
		}
	}
	if v != nil && v.HDR != "" {
		toneMapFirst := func(hs []Hardware) []Hardware {
			out := make([]Hardware, 0, len(hs))
			for _, h := range hs {
				if h.ToneMap {
					out = append(out, h)
				}
			}
			for _, h := range hs {
				if !h.ToneMap {
					out = append(out, h)
				}
			}
			return out
		}
		both, encodeOnly = toneMapFirst(both), toneMapFirst(encodeOnly)
	}
	return append(append(both, encodeOnly...), Hardware{Backend: Software})
}

// Hardware is the first working way to use a backend on any device, or the
// processor when none works (tests, and checking an expected backend).
func (d *Detection) Hardware(b Backend) Hardware {
	for _, h := range d.Options(Policy{Backend: string(b)}) {
		return h
	}
	return Hardware{Backend: Software}
}
