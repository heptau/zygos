// Package qnscale talks to Renpho and other QN / Yolanda / Lefu body-fat
// scales over a GATT connection: they send nothing useful in their
// advertisements, the app has to connect, answer a short handshake and then
// receives the weight and the resistance (impedance) of the person.
//
// Two unrelated protocols are sold under the same names (Renpho ES-CS20M,
// Elis 1, ES-26M, FITINDEX, QN-Scale, ...):
//
//   - QN: service FFE0 (FFE1 notify, FFE3/FFE4 write) or FFF0 (FFF1 notify,
//     FFF2 write); frames "op len proto ... checksum";
//   - Lefu "55 AA": service 0x1A10 (0x2A10 notify, 0x2A11 write); frames
//     "55 AA cmd len16 payload checksum".
//
// STATUS: PROVISIONAL, from public reverse-engineering (PROTOCOLS.md); not
// tried on a scale of the owner's. Not supported: QN units with the JieLi
// AE00 challenge (newer firmware), scrambled resistance of some "VA" units,
// stored offline records, pounds.
package qnscale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

// Driver is the QN / Lefu connectable driver.
type Driver struct{}

// ID implements device.Driver.
func (Driver) ID() string { return "qnscale" }

const (
	lefuCompany = 0x1A10
	svcLefu     = "1a10"
)

type family int

const (
	famNone family = iota
	famQN
	famLefu
)

func classify(a ble.Advertisement) family {
	name := strings.ToLower(a.LocalName)
	m := a.ManufacturerData
	switch {
	case len(m) >= 4 && int(m[0])|int(m[1])<<8 == lefuCompany && m[2] == 0x00 && m[3] == 0x04,
		a.HasService(svcLefu),
		strings.HasPrefix(name, "es-cs20m"), strings.HasPrefix(name, "es-32md"):
		return famLefu
	case strings.HasPrefix(name, "qn-scale"), strings.HasPrefix(name, "renpho-scale"):
		return famQN
	}
	return famNone
}

// Match implements device.Driver.
func (Driver) Match(a ble.Advertisement) (string, bool) {
	name := strings.TrimSpace(a.LocalName)
	switch classify(a) {
	case famLefu:
		if name == "" {
			name = "Renpho ES-CS20M"
		}
		return name + " (Lefu)", true
	case famQN:
		return name + " (QN)", true
	}
	return "", false
}

// Decode implements device.Driver: these scales broadcast no measurements.
func (Driver) Decode(ble.Advertisement) (*device.Reading, error) { return nil, device.ErrUnsupported }

// Services implements device.Connectable.
func (Driver) Services(a ble.Advertisement) []string {
	if classify(a) == famLefu {
		return []string{svcLefu}
	}
	return []string{"ffe0", "fff0", "ae00"}
}

// Measure implements device.Connectable.
func (Driver) Measure(ctx context.Context, a ble.Advertisement, s device.Session) error {
	if classify(a) == famLefu {
		return measureLefu(ctx, s)
	}
	return measureQN(ctx, s)
}

func logf(s device.Session, format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func sum(b []byte) byte {
	var c byte
	for _, x := range b {
		c += x
	}
	return c
}

// withSum appends the checksum (low byte of the sum of all bytes).
func withSum(b ...byte) []byte { return append(b, sum(b)) }

// frames subscribes and returns a channel of the notified frames.
func frames(ctx context.Context, s device.Session, svc, chr string) (<-chan []byte, error) {
	ch := make(chan []byte, 64)
	err := s.Link.Subscribe(ctx, svc, chr, func(b []byte) {
		select {
		case ch <- b:
		default:
		}
	})
	return ch, err
}

// errDone ends a session normally.
var errDone = errors.New("done")

// loop feeds frames to handle until it returns errDone, the link drops or ctx ends.
func loop(ctx context.Context, s device.Session, in <-chan []byte, handle func([]byte) error) error {
	for {
		select {
		case f := <-in:
			if err := handle(f); err != nil {
				if errors.Is(err, errDone) {
					return nil
				}
				return err
			}
		case <-s.Link.Done():
			return ble.ErrDisconnected
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func be16(b []byte) int { return int(b[0])<<8 | int(b[1]) }

// ----- QN -----

// qnEpoch: the time command counts seconds from 2000-01-01 (sources disagree
// about the time zone; it only sets the scale's own clock).
var qnEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func measureQN(ctx context.Context, s device.Session) error {
	l := s.Link
	var notify, write, writeTime string
	var svc string
	switch {
	case l.Has("ffe0", "ffe1"):
		svc, notify, write, writeTime = "ffe0", "ffe1", "ffe3", "ffe4"
		if !l.Has(svc, writeTime) {
			writeTime = write
		}
	case l.Has("fff0", "fff1"):
		svc, notify, write, writeTime = "fff0", "fff1", "fff2", "fff2"
	default:
		return fmt.Errorf("qnscale: no QN service (FFE0/FFF0)")
	}
	if l.Has("ae00", "ae02") {
		// Newer firmware waits for an answer to a JieLi challenge before it sends weights.
		logf(s, "qnscale: this scale uses the JieLi AE00 challenge, which Zygos does not implement yet")
	}
	in, err := frames(ctx, s, svc, notify)
	if err != nil {
		return err
	}
	send := func(chr string, b []byte) error { return l.Write(ctx, svc, chr, b, true) }
	proto := byte(0xFF)
	divisor := 100.0
	return loop(ctx, s, in, func(f []byte) error {
		if len(f) < 3 || int(f[1]) != len(f) || sum(f[:len(f)-1]) != f[len(f)-1] {
			logf(s, "qnscale: ignoring frame % x", f)
			return nil
		}
		proto = f[2]
		switch f[0] {
		case 0x12: // scale info: [10] bit 0 = weight in 1/100
			if len(f) > 10 && f[10]&0x01 == 0 {
				divisor = 10
			}
			return send(write, withSum(0x13, 0x09, proto, 0x01, 0x10, 0x00, 0x00, 0x00)) // kg
		case 0x14:
			secs := uint32(time.Now().UTC().Sub(qnEpoch) / time.Second)
			return send(writeTime, withSum(0x20, 0x08, proto, byte(secs), byte(secs>>8), byte(secs>>16), byte(secs>>24)))
		case 0x21:
			if f[1] >= 0x05 && proto == 0xFF {
				// Extended ("VA") units store the reading offline unless they get a profile. Zygos computes
				// body composition itself, so a neutral guest profile is enough: male, 30 years, 170 cm, BIA on.
				return send(write, withSum(0xA0, 0x0D, 0x02, 0xFE, 0xFF, 0xEE, 0x00, 30, 0x06, 0xA4, 0x04, 0x02))
			}
			return nil
		case 0x10:
			r, final := decodeQN(f, divisor)
			if r == nil {
				return nil
			}
			s.Emit(*r)
			if final {
				_ = send(write, withSum(0x1F, 0x05, proto, 0x10))
				return errDone
			}
		}
		return nil
	})
}

// decodeQN decodes a 0x10 measurement frame (classic 11 bytes or VA 14/15).
func decodeQN(f []byte, divisor float64) (*device.Reading, bool) {
	r := &device.Reading{At: time.Now(), Protocol: "qn", Raw: append([]byte(nil), f...), Extra: map[string]any{}}
	var final bool
	var r1, r2 int
	switch f[1] {
	case 0x0b:
		r.WeightKg = float64(be16(f[3:5])) / divisor
		final = f[5] == 0x01
		r1, r2 = be16(f[6:8]), be16(f[8:10])
		r.Extra["status"] = int(f[5])
	case 0x0e, 0x0f:
		r.Protocol = "qn-va"
		r.WeightKg = float64(be16(f[5:7])) / 100
		final = f[4] == 0x02
		r1, r2 = be16(f[7:9]), be16(f[9:11])
		r.Extra["status"], r.Extra["slot"], r.Extra["scale_fat_pct"] = int(f[4]), int(f[3]), float64(be16(f[11:13]))/10
	default:
		return nil, false
	}
	r.Final = final && r.WeightKg > 0
	if r.Final && r1 > 0 {
		imp := r1
		r.ImpedanceOhm = &imp
		r.Extra["r1"], r.Extra["r2"] = r1, r2
	}
	return r, r.Final
}

// ----- Lefu "55 AA" -----

func measureLefu(ctx context.Context, s device.Session) error {
	in, err := frames(ctx, s, svcLefu, "2a10")
	if err != nil {
		return err
	}
	return loop(ctx, s, in, func(f []byte) error {
		cmd, payload, ok := parseLefu(f)
		if !ok {
			logf(s, "qnscale: ignoring frame % x", f)
			return nil
		}
		switch cmd {
		case 0x11:
			if len(payload) > 0 && payload[0] == 0 {
				return errDone // the scale switched off
			}
		case 0x14, 0x18:
			r := decodeLefu(f, cmd, payload)
			if r == nil {
				return nil
			}
			s.Emit(*r)
			if r.Final {
				return errDone
			}
		}
		return nil
	})
}

func parseLefu(f []byte) (cmd byte, payload []byte, ok bool) {
	if len(f) < 6 || f[0] != 0x55 || f[1] != 0xAA {
		return 0, nil, false
	}
	n := be16(f[3:5])
	if len(f) != 5+n+1 || sum(f[:len(f)-1]) != f[len(f)-1] {
		return 0, nil, false
	}
	return f[2], f[5 : 5+n], true
}

func decodeLefu(f []byte, cmd byte, p []byte) *device.Reading {
	r := &device.Reading{At: time.Now(), Protocol: "lefu", Raw: append([]byte(nil), f...), Extra: map[string]any{"status": 0}}
	var res int
	switch {
	case cmd == 0x14 && len(p) >= 7:
		r.WeightKg = float64(uint32(p[1])<<24|uint32(p[2])<<16|uint32(p[3])<<8|uint32(p[4])) / 100
		r.Final = p[0]&0x0F == 1
		res = be16(p[5:7])
	case cmd == 0x18 && len(p) >= 13:
		r.WeightKg = float64(uint32(p[3])<<24|uint32(p[4])<<16|uint32(p[5])<<8|uint32(p[6])) / 100
		r.Final = true
		res = be16(p[7:9])
		r.Extra["slot"], r.Extra["scale_fat_pct"] = int(p[2]), float64(be16(p[11:13]))/10
	default:
		return nil
	}
	r.Extra["status"] = int(p[0])
	r.Final = r.Final && r.WeightKg > 0
	if r.Final && res > 0 {
		r.ImpedanceOhm = &res
	}
	return r
}
