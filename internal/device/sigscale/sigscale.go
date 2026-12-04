// Package sigscale talks to scales that implement the Bluetooth SIG standard
// profiles over a GATT connection: Weight Scale Service (0x181D, Weight
// Measurement 0x2A9D), Body Composition Service (0x181B, Body Composition
// Measurement 0x2A9C, which can carry the impedance) and User Data Service
// (0x181C). That is most Beurer and Sanitas scales with an app (BF 105, 500,
// 600, 720, 850, 950, 1000, SBF 72/73/76/77) and others.
//
// A UDS scale only sends measurements of a user that the app registered on it
// and that gave its consent code. Zygos registers ONE user of its own on the
// scale (the slot and the consent code are kept in the scale's config), gives
// the scale a neutral profile (the scale's own body-fat estimate is not used:
// Zygos computes body composition from the impedance) and, after the consent,
// asks the scale to measure the person standing on it ("take measurement").
// Who it was is decided by Zygos's matcher, as for every scale.
//
// STATUS: PROVISIONAL, from the SIG specifications and public
// reverse-engineering (PROTOCOLS.md); not tried on a scale of the owner's.
// The BF 720 family needs bonding (macOS asks to pair on first use). Not
// supported: the old proprietary Beurer/Sanitas protocol (BF 700/710/800,
// SBF 70, Silvercrest SBF 75), multi-packet body composition records.
package sigscale

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/heptau/zygos/internal/ble"
	"github.com/heptau/zygos/internal/device"
)

// Service and characteristic UUIDs (16-bit SIG and Beurer vendor ones).
const (
	svcWeight   = "181d"
	chrWeight   = "2a9d"
	svcBody     = "181b"
	chrBody     = "2a9c"
	svcUser     = "181c"
	chrUCP      = "2a9f"
	chrDOB      = "2a85"
	chrGender   = "2a8c"
	chrHeight   = "2a8e"
	chrDBChange = "2a99"
	svcTime     = "1805"
	chrTime     = "2a2b"
)

// takeMeasurement lists the vendor characteristics that make a Beurer scale
// measure the consented user now (they differ between models; the first one
// the scale offers is used).
var takeMeasurement = [][2]string{{"ffff", "0006"}, {"fff0", "fff4"}, {"ffff", "fff4"}}

// Config keys kept by the driver.
const (
	KeyUserIndex = "uds_user_index"
	KeyConsent   = "uds_consent_code"
)

// How long to wait for the scale's answer to a User Control Point request,
// and for the body composition record that belongs to a weight.
var (
	ucpTimeout  = 10 * time.Second
	pairTimeout = 5 * time.Second
)

// Driver is the standard-profile scale driver.
type Driver struct{}

// ID implements device.Driver.
func (Driver) ID() string { return "sigscale" }

var knownNames = []string{"bf105", "bf500", "bf600", "bf720", "bf788", "bf850", "bf915", "bf950", "bf1000",
	"sbf72", "sbf73", "sbf76", "sbf77"}

// Match implements device.Driver: a scale advertising the Weight Scale or
// Body Composition service, or a known Beurer / Sanitas name.
func (Driver) Match(a ble.Advertisement) (string, bool) {
	name := strings.TrimSpace(a.LocalName)
	compact := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(name))
	known := false
	for _, n := range knownNames {
		if strings.Contains(compact, n) {
			known = true
		}
	}
	if !known && !a.HasService(svcWeight) && !a.HasService(svcBody) {
		return "", false
	}
	// Xiaomi scales broadcast whole measurements as service data of these services: they are not
	// connected to (package miscale). A Beurer BF 915 sends a single byte there (a pending reading).
	if len(a.ServiceDataFor(svcWeight)) >= 10 || len(a.ServiceDataFor(svcBody)) >= 10 {
		return "", false
	}
	if name == "" {
		name = "Bluetooth standard scale"
	}
	return name, true
}

// Decode implements device.Driver: the measurements come over the connection.
func (Driver) Decode(ble.Advertisement) (*device.Reading, error) { return nil, device.ErrUnsupported }

// Services implements device.Connectable.
func (Driver) Services(ble.Advertisement) []string {
	return []string{svcWeight, svcBody, svcUser, svcTime, "ffff", "fff0"}
}

type event struct {
	chr  string
	data []byte
}

func logf(s device.Session, format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// Measure implements device.Connectable.
func (Driver) Measure(ctx context.Context, _ ble.Advertisement, s device.Session) error {
	l := s.Link
	if !l.Has(svcWeight, chrWeight) {
		return fmt.Errorf("sigscale: no Weight Measurement characteristic")
	}
	in := make(chan event, 64)
	sub := func(svc, chr string) error {
		return l.Subscribe(ctx, svc, chr, func(b []byte) {
			select {
			case in <- event{chr, b}:
			default:
			}
		})
	}
	if err := sub(svcWeight, chrWeight); err != nil {
		return err
	}
	hasBody := l.Has(svcBody, chrBody)
	if hasBody {
		if err := sub(svcBody, chrBody); err != nil {
			return err
		}
	}
	hasUDS := l.Has(svcUser, chrUCP)
	if hasUDS {
		if err := sub(svcUser, chrUCP); err != nil {
			return err
		}
	}
	if l.Has(svcTime, chrTime) {
		if err := l.Write(ctx, svcTime, chrTime, currentTime(time.Now()), true); err != nil {
			logf(s, "sigscale: setting the time: %v", err)
		}
	}
	m := &measurer{s: s, in: in, hasBody: hasBody}
	if hasUDS {
		if err := m.consent(ctx); err != nil {
			return err
		}
		for _, c := range takeMeasurement {
			if l.Has(c[0], c[1]) {
				if err := l.Write(ctx, c[0], c[1], []byte{0x00}, true); err != nil {
					logf(s, "sigscale: take measurement: %v", err)
				}
				break
			}
		}
	}
	return m.run(ctx)
}

// currentTime encodes the Current Time characteristic (0x2A2B).
func currentTime(t time.Time) []byte {
	dow := int(t.Weekday())
	if dow == 0 {
		dow = 7
	}
	return []byte{byte(t.Year()), byte(t.Year() >> 8), byte(t.Month()), byte(t.Day()), byte(t.Hour()), byte(t.Minute()),
		byte(t.Second()), byte(dow), 0, 0}
}

type measurer struct {
	s       device.Session
	in      chan event
	hasBody bool
	early   []event // measurements that arrived while waiting for a UCP answer
}

// ucp sends a User Control Point request and waits for its response
// (0x20, opcode, result, parameters...).
func (m *measurer) ucp(ctx context.Context, req []byte) ([]byte, error) {
	if err := m.s.Link.Write(ctx, svcUser, chrUCP, req, true); err != nil {
		return nil, err
	}
	timer := time.NewTimer(ucpTimeout)
	defer timer.Stop()
	for {
		select {
		case e := <-m.in:
			if e.chr != chrUCP {
				m.early = append(m.early, e)
				continue
			}
			if len(e.data) >= 3 && e.data[0] == 0x20 && e.data[1] == req[0] {
				return e.data, nil
			}
		case <-timer.C:
			return nil, fmt.Errorf("sigscale: no answer to user control point opcode %#x", req[0])
		case <-m.s.Link.Done():
			return nil, ble.ErrDisconnected
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// errNotAuthorised: the scale forgot Zygos's user (reset, deleted on the scale).
var errNotAuthorised = errors.New("sigscale: the scale refused the consent code")

// consent registers Zygos's user on the scale when needed and gives its consent.
func (m *measurer) consent(ctx context.Context) error {
	cfg := device.Config{}
	for k, v := range m.s.Config {
		cfg[k] = v
	}
	// The slot is one byte and the consent code two bytes on the wire: a stored value outside that range
	// (a hand-edited config) counts as "not registered" instead of being silently truncated.
	idx64, err1 := strconv.ParseUint(cfg[KeyUserIndex], 10, 8)
	code64, err2 := strconv.ParseUint(cfg[KeyConsent], 10, 16)
	idx, code := int(idx64), int(code64)
	registered := err1 == nil && err2 == nil
	if !registered {
		code = rand.IntN(10000)
		resp, err := m.ucp(ctx, []byte{0x01, byte(code & 0xff), byte((code >> 8) & 0xff)})
		if err != nil {
			return err
		}
		if resp[2] != 0x01 || len(resp) < 4 {
			return fmt.Errorf("sigscale: registering a user failed (result %#x; are all user slots taken?)", resp[2])
		}
		idx = int(resp[3])
		cfg[KeyUserIndex], cfg[KeyConsent] = strconv.Itoa(idx), strconv.Itoa(code)
		if m.s.SaveConfig != nil {
			if err := m.s.SaveConfig(cfg); err != nil {
				return err
			}
		}
		logf(m.s, "sigscale: registered user slot %d on the scale", idx)
	}
	resp, err := m.ucp(ctx, []byte{0x02, byte(idx & 0xff), byte(code & 0xff), byte((code >> 8) & 0xff)})
	if err != nil {
		return err
	}
	switch resp[2] {
	case 0x01:
	case 0x05:
		// Forget the slot: the next connection registers a new one.
		delete(cfg, KeyUserIndex)
		delete(cfg, KeyConsent)
		if m.s.SaveConfig != nil {
			_ = m.s.SaveConfig(cfg)
		}
		return errNotAuthorised
	default:
		return fmt.Errorf("sigscale: consent failed (result %#x)", resp[2])
	}
	if !registered {
		m.writeProfile(ctx)
	}
	return nil
}

// writeProfile gives the new user a neutral profile (born 1990-01-01, male,
// 175 cm): the scale needs one, Zygos does not use the scale's estimates.
func (m *measurer) writeProfile(ctx context.Context) {
	l := m.s.Link
	for _, w := range []struct {
		chr  string
		data []byte
	}{
		{chrDOB, []byte{0xC6, 0x07, 1, 1}},
		{chrGender, []byte{0}},
		{chrHeight, []byte{175}},
	} {
		if l.Has(svcUser, w.chr) {
			if err := l.Write(ctx, svcUser, w.chr, w.data, true); err != nil {
				logf(m.s, "sigscale: writing the profile (%s): %v", w.chr, err)
			}
		}
	}
	if l.Has(svcUser, chrDBChange) {
		v := uint32(0)
		if b, err := l.Read(ctx, svcUser, chrDBChange); err == nil && len(b) >= 4 {
			v = uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
		}
		v++
		_ = l.Write(ctx, svcUser, chrDBChange, []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}, true)
	}
}

// run collects measurements until the scale disconnects: a weight is paired
// with the body composition record that follows (or precedes) it.
func (m *measurer) run(ctx context.Context) error {
	var weight *device.Reading
	var body *bodyComp
	var deadline <-chan time.Time
	flush := func() {
		if weight == nil && (body == nil || body.weightKg == 0) {
			weight, body, deadline = nil, nil, nil
			return
		}
		r := weight
		if r == nil {
			r = &device.Reading{At: body.at, WeightKg: body.weightKg, Protocol: "sig-bcs", Extra: map[string]any{}}
		}
		if body != nil {
			r.ImpedanceOhm = body.impedance
			if body.fatPct != nil {
				r.Extra["scale_fat_pct"] = *body.fatPct
			}
			r.Raw = append(append([]byte(nil), r.Raw...), body.raw...)
		}
		r.Final = true
		m.s.Emit(*r)
		weight, body, deadline = nil, nil, nil
	}
	handle := func(e event) {
		switch e.chr {
		case chrWeight:
			r, err := parseWeight(e.data, time.Now())
			if err != nil {
				logf(m.s, "sigscale: %v", err)
				return
			}
			if weight != nil {
				flush()
			}
			weight = r
		case chrBody:
			b, err := parseBody(e.data, time.Now())
			if err != nil {
				logf(m.s, "sigscale: %v", err)
				return
			}
			if body != nil {
				flush()
			}
			body = b
		default:
			return
		}
		if (weight != nil && body != nil) || (weight != nil && !m.hasBody) {
			flush()
			return
		}
		deadline = time.After(pairTimeout)
	}
	for _, e := range m.early {
		handle(e)
	}
	for {
		select {
		case e := <-m.in:
			handle(e)
		case <-deadline:
			flush()
		case <-m.s.Link.Done():
			flush()
			return nil // the scale ends the session by disconnecting
		case <-ctx.Done():
			flush()
			return ctx.Err()
		}
	}
}

const lbKg = 0.45359237

// readTime decodes a 7-byte Date Time (zero year = not set) as local time.
func readTime(b []byte) (time.Time, bool) {
	y := int(b[0]) | int(b[1])<<8
	if y == 0 || b[2] == 0 || b[3] == 0 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), 0, time.Local), true
}

// parseWeight decodes a Weight Measurement (0x2A9D).
func parseWeight(b []byte, now time.Time) (*device.Reading, error) {
	if len(b) < 3 {
		return nil, fmt.Errorf("weight measurement too short: % x", b)
	}
	flags := b[0]
	raw := int(b[1]) | int(b[2])<<8
	if raw == 0xFFFF {
		return nil, fmt.Errorf("weight not available")
	}
	r := &device.Reading{At: now, Protocol: "sig-wss", Raw: append([]byte(nil), b...), Extra: map[string]any{}}
	if flags&0x01 != 0 {
		r.WeightKg = float64(raw) * 0.01 * lbKg
	} else {
		r.WeightKg = float64(raw) * 0.005
	}
	i := 3
	if flags&0x02 != 0 {
		if len(b) < i+7 {
			return nil, fmt.Errorf("weight measurement: truncated time stamp")
		}
		if t, ok := readTime(b[i : i+7]); ok {
			r.At = t
		}
		i += 7
	}
	if flags&0x04 != 0 && len(b) > i {
		r.Extra["scale_user"] = int(b[i])
	}
	return r, nil
}

type bodyComp struct {
	at        time.Time
	fatPct    *float64
	impedance *int
	weightKg  float64
	raw       []byte
}

// parseBody decodes a Body Composition Measurement (0x2A9C).
func parseBody(b []byte, now time.Time) (*bodyComp, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("body composition too short: % x", b)
	}
	flags := int(b[0]) | int(b[1])<<8
	if flags&0x1000 != 0 {
		return nil, fmt.Errorf("multi-packet body composition records are not supported")
	}
	bc := &bodyComp{at: now, raw: append([]byte(nil), b...)}
	if fat := int(b[2]) | int(b[3])<<8; fat != 0xFFFF && fat != 0 {
		v := float64(fat) / 10
		bc.fatPct = &v
	}
	imperial := flags&0x0001 != 0
	i := 4
	u16 := func() (int, bool) {
		if len(b) < i+2 {
			return 0, false
		}
		v := int(b[i]) | int(b[i+1])<<8
		i += 2
		return v, true
	}
	if flags&0x0002 != 0 {
		if len(b) < i+7 {
			return nil, fmt.Errorf("body composition: truncated time stamp")
		}
		if t, ok := readTime(b[i : i+7]); ok {
			bc.at = t
		}
		i += 7
	}
	if flags&0x0004 != 0 {
		i++
	}
	// BMR, muscle %, muscle mass, fat-free mass, soft lean mass, body water mass: skipped (2 bytes each).
	for bit := 3; bit <= 8; bit++ {
		if flags&(1<<bit) != 0 {
			if _, ok := u16(); !ok {
				return nil, fmt.Errorf("body composition truncated")
			}
		}
	}
	if flags&0x0200 != 0 {
		v, ok := u16()
		if !ok {
			return nil, fmt.Errorf("body composition truncated")
		}
		if v != 0xFFFF && v != 0 {
			ohm := (v + 5) / 10 // 0.1 Ω units
			bc.impedance = &ohm
		}
	}
	if flags&0x0400 != 0 {
		v, ok := u16()
		if !ok {
			return nil, fmt.Errorf("body composition truncated")
		}
		if v != 0xFFFF {
			if imperial {
				bc.weightKg = float64(v) * 0.01 * lbKg
			} else {
				bc.weightKg = float64(v) * 0.005
			}
		}
	}
	return bc, nil
}
