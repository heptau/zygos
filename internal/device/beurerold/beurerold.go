// Package beurerold talks to the older Beurer / Sanitas body-fat scales that
// use the vendor protocol on service 0xFFE0 (characteristic 0xFFE1) instead of
// the Bluetooth SIG weight services: Beurer BF 700 / 710 / 800 (also sold as
// RT-Libra), Sanitas SBF 70 and Silvercrest SBF 75. Like the other connected
// scales they broadcast nothing useful: Zygos has to connect, answer a short
// handshake, register ONE user of its own on the scale and ask it to measure.
//
// Frames: the first byte is the start byte (0xF7 for BF 700/800, 0xE7 for the
// rest; the low nibble 6, 9, A replaces 7 for init, set-time, disconnect),
// the second the command. There is no checksum. Multi-byte numbers are big
// endian. Multi-part frames ([sb, cmd, count, index, data...]) are each
// answered with [sb, 0xF1, cmd, count, index].
//
// STATUS: PROVISIONAL, from a public description of the protocol
// (PROTOCOLS.md); never tried on a real scale. Not done: stored measurements
// (they are neither read nor deleted), pounds and stones, bonding quirks of
// specific firmware.
package beurerold

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

// Driver is the old Beurer / Sanitas connectable driver.
type Driver struct{}

// ID implements device.Driver.
func (Driver) ID() string { return "beurerold" }

const (
	svc = "ffe0"
	chr = "ffe1"

	cmdUserAdd    = 0x31
	cmdUserList   = 0x33
	cmdDoMeasure  = 0x40
	cmdDeleteSave = 0x43
	cmdSetUnit    = 0x4D
	cmdStatus     = 0x4F
	cmdAck        = 0xF1 // host -> scale
	rUserInfo     = 0x34
	rWeight       = 0x58
	rMeasurement  = 0x59
	rScaleAck     = 0xF0
	unitKg        = 1
	nick          = "ZYG"
	firstUID      = 100
	profileYear   = 90 // 1990, neutral guest profile: Zygos computes the composition itself
	profileHeight = 170
	profileSex    = 0x80 | 3 // male, activity level 3
)

// names of the supported scales (lower case, matched as substrings), with the
// start byte of the family they belong to.
var (
	famF = []string{"bf-700", "bf-800", "rt-libra", "libra-b", "libra-w"} // start byte 0xF7
	famE = []string{"bf700", "bf-710", "bf710", "sbf70", "sbf-70", "sbf75", "sbf-75", "aicdscale1"}
)

func startByte(name string) (byte, bool) {
	n := strings.ToLower(name)
	for _, s := range famF {
		if strings.Contains(n, s) {
			return 0xF7, true
		}
	}
	for _, s := range famE {
		if strings.Contains(n, s) {
			return 0xE7, true
		}
	}
	return 0, false
}

// Match implements device.Driver.
func (Driver) Match(a ble.Advertisement) (string, bool) {
	if _, ok := startByte(a.LocalName); !ok {
		return "", false
	}
	return strings.TrimSpace(a.LocalName), true
}

// Decode implements device.Driver: these scales broadcast no measurements.
func (Driver) Decode(ble.Advertisement) (*device.Reading, error) { return nil, device.ErrUnsupported }

// Services implements device.Connectable.
func (Driver) Services(ble.Advertisement) []string { return []string{svc} }

func logf(s device.Session, format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

var errDone = errors.New("done")

// user is one user stored on the scale.
type user struct {
	uid  [8]byte
	name string
}

func uidValue(u [8]byte) uint64 {
	var v uint64
	for _, b := range u {
		v = v<<8 | uint64(b)
	}
	return v
}

func uidBytes(v uint64) (u [8]byte) {
	for i := 7; i >= 0; i-- {
		u[i] = byte(v)
		v >>= 8
	}
	return u
}

// Measure implements device.Connectable.
func (Driver) Measure(ctx context.Context, a ble.Advertisement, s device.Session) error {
	sb, ok := startByte(a.LocalName)
	if !ok {
		return fmt.Errorf("beurerold: unknown model %q", a.LocalName)
	}
	in := make(chan []byte, 64)
	if err := s.Link.Subscribe(ctx, svc, chr, func(b []byte) {
		select {
		case in <- b:
		default:
		}
	}); err != nil {
		return err
	}
	send := func(b ...byte) error { return s.Link.Write(ctx, svc, chr, b, true) }
	altInit, altTime := sb&0xF0|0x6, sb&0xF0|0x9
	ack := func(f []byte) error { return send(sb, cmdAck, f[1], f[2], f[3]) }

	if err := send(altInit, 0x01); err != nil {
		return err
	}

	st := &state{sb: sb}
	handle := func(f []byte) error {
		if len(f) < 1 {
			return nil
		}
		if f[0] == altInit {
			// Init acknowledged: set the clock, then ask for the status.
			now := uint32(time.Now().Unix())
			if err := send(altTime, byte(now>>24), byte(now>>16), byte(now>>8), byte(now)); err != nil {
				return err
			}
			return send(sb, cmdStatus, 0, 0, 0, 0, 0, 0, 0, 0)
		}
		if f[0] != sb || len(f) < 2 {
			logf(s, "beurerold: ignoring frame % x", f)
			return nil
		}
		switch f[1] {
		case rScaleAck:
			return st.scaleAck(f, send, s)
		case rUserInfo:
			if len(f) < 16 {
				return nil
			}
			if err := ack(f); err != nil {
				return err
			}
			var u user
			copy(u.uid[:], f[4:12])
			u.name = strings.TrimRight(string(f[12:15]), "\x00")
			st.users = append(st.users, u)
			if int(f[3]) >= int(f[2]) {
				st.listed = true
				return st.afterList(send)
			}
		case rWeight:
			if len(f) < 5 {
				return nil
			}
			kg := float64(be16(f[3:5])) * 50 / 1000
			if kg > 0 {
				s.Emit(device.Reading{At: time.Now(), WeightKg: kg, Protocol: "beurer-old", Raw: append([]byte(nil), f...), Extra: map[string]any{"live_flag": int(f[2])}})
			}
		case rMeasurement:
			if len(f) < 4 {
				return nil
			}
			if err := ack(f); err != nil {
				return err
			}
			count, index := int(f[2]), int(f[3])
			if index >= 2 && len(f) > 4 {
				st.record = append(st.record, f[4:]...)
			}
			if index >= count && count >= 2 {
				r := decodeRecord(st.record)
				st.record = nil
				if r == nil {
					logf(s, "beurerold: short measurement record")
					return nil
				}
				r.Raw = append([]byte(nil), f...)
				s.Emit(*r)
				_ = send(sb, cmdDeleteSave, st.uid[0], st.uid[1], st.uid[2], st.uid[3], st.uid[4], st.uid[5], st.uid[6], st.uid[7])
				return errDone
			}
		default:
			logf(s, "beurerold: ignoring frame % x", f)
		}
		return nil
	}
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

// state is the progress of one session.
type state struct {
	sb        byte
	users     []user
	listCount int
	listed    bool
	uid       [8]byte
	haveUID   bool
	record    []byte
}

func (st *state) scaleAck(f []byte, send func(...byte) error, s device.Session) error {
	if len(f) < 4 {
		return nil
	}
	sb := f[0]
	switch f[2] {
	case cmdStatus:
		if len(f) > 7 && f[7] != unitKg {
			return send(sb, cmdSetUnit, unitKg)
		}
		return send(sb, cmdUserList)
	case cmdSetUnit:
		return send(sb, cmdUserList)
	case cmdUserList:
		if len(f) > 4 {
			st.listCount = int(f[4])
		}
		if st.listCount == 0 {
			st.listed = true
			return st.afterList(send)
		}
	case cmdUserAdd:
		if f[3] != 0 {
			return fmt.Errorf("beurerold: scale refused the new user (full?)")
		}
		return st.measure(send, sb)
	case cmdDoMeasure:
		if f[3] != 0 {
			return fmt.Errorf("beurerold: scale refused to measure")
		}
		logf(s, "beurerold: waiting for the weighing")
	}
	return nil
}

// afterList finds or registers the Zygos user.
func (st *state) afterList(send func(...byte) error) error {
	sb := st.sb
	var max uint64 = firstUID - 1
	for _, u := range st.users {
		if u.name == nick {
			st.uid, st.haveUID = u.uid, true
			return st.measure(send, sb)
		}
		if v := uidValue(u.uid); v > max {
			max = v
		}
	}
	uid := uidBytes(max + 1)
	st.uid, st.haveUID = uid, true
	b := []byte{sb, cmdUserAdd}
	b = append(b, uid[:]...)
	b = append(b, nick[0], nick[1], nick[2], profileYear, 0, 1, profileHeight, profileSex)
	return send(b...)
}

func (st *state) measure(send func(...byte) error, sb byte) error {
	b := []byte{sb, cmdDoMeasure}
	b = append(b, st.uid[:]...)
	return send(b...)
}

// decodeRecord decodes the reassembled measurement record: timestamp (4),
// weight 50 g (2), impedance (2), fat/water/muscle 0.1 % (2 each), bone 50 g.
func decodeRecord(b []byte) *device.Reading {
	if len(b) < 8 {
		return nil
	}
	r := &device.Reading{At: time.Now(), Final: true, Protocol: "beurer-old", Extra: map[string]any{}}
	ts := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	r.Extra["scale_time"] = int64(ts & 0x7FFFFFFF)
	r.WeightKg = float64(be16(b[4:6])) * 50 / 1000
	if r.WeightKg <= 0 {
		return nil
	}
	if imp := be16(b[6:8]); imp > 0 {
		r.ImpedanceOhm = &imp
	}
	if len(b) >= 10 {
		r.Extra["scale_fat_pct"] = float64(be16(b[8:10])) / 10
	}
	return r
}
