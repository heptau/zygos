# Scale protocols (research notes, 2026-12-02)

Facts collected from public sources for the drivers in this directory. None of the drivers has been
tried on a real scale except `okok` C0 (see SPEC.md step 12). openScale and ble-scale-sync are GPL-3:
only facts were taken from them, never code. renpho-escs20m is MIT.

Sources: openScale `android_app/.../core/bluetooth/scales/*.kt` [O], KristianP26/ble-scale-sync [B],
ronnnnnnnnnnnnn/renpho-escs20m [R], Bluetooth-Devices/xiaomi-ble `parser.py`, `devices.py`, `tests/test_parser.py` [X],
ESPHome `xiaomi_miscale`, `xiaomi_ble`, `xiaomi_body_scale` [E], ipanalytics/Xiaomi-Scale-Unlocked-Reverse-Engineering [I],
Bluetooth SIG WSS/BCS/UDS specs.

## Xiaomi, unencrypted broadcast (driver `miscale`)

- Mi Body Composition Scale 2 (XMTZC05HM, "MIBFS"): service data 0x181B, 13 B. [0] control (0x02 kg, bit0 lb),
  [1] flags (0x02 impedance, 0x20 stabilized, 0x80 removed, 0x04 seen, unknown), [2..8] scale clock, [9..10] impedance LE Ω
  (0xFFFD absent), [11..12] weight LE /200 kg. Frames: `0224b2070104030637fdff983a` 75.00 kg no impedance [I];
  `0226ea070b10173427bc01023a` 74.25 kg 444 Ω [B issue #134]; `0226b20705040f0201ac018642` 85.15 kg 428 Ω [X].
- Mi Smart Scale (XMTZC01HM / XMTZC04HM): service data 0x181D, 10 B. [0] control: bit0 lb, bit4 jin, bit5 stabilized,
  bit7 removed, bit1 always set; [1..2] weight LE /200 kg (lb, jin /100); [3..9] clock. Frames [X]: `229e43e507040b101301`
  86.55 kg stable; `a22044b20701010a1a15` 87.2 kg removed; `800000e507040b101301` reset.

## Xiaomi S200 / S400 / S400 Pro, encrypted MiBeacon (driver `xiaomi`)

- Service data 0xFE95. [0..1] frame control LE: bit3 encrypted, bit4 MAC included, bit5 capability, bit6 object,
  bits 12-15 version. [2..3] product id LE, [4] frame counter, then optional MAC (6, reversed), optional capability
  (+1 IO byte if cap & 0x20), then the (encrypted) object section.
- v4/v5 encryption: AES-128-CCM, tag 4 B, AAD = `11`, nonce = MAC reversed (6) + frame[2..4] (3) + ext counter (3).
  Layout: payload = data[i:-7], ext counter = data[-7:-4], MIC = data[-4:]. Needs the bindkey (32 hex, Xiaomi cloud)
  AND the MAC: the scale frames carry no MAC and macOS hides it, so the user enters both.
- Objects: id u16 LE, len u8, payload. 0x4E16 (S200): profile u8, weight u32 LE /100 kg (broadcast only when final).
  0x6E16 (S400): profile u8, v u32 LE: mass = v & 0x7FF /10 kg (0x7FF = none on Pro), HR = ((v>>11)&0x7F)+50 if raw 1..126,
  impedance = (v>>18)/10 Ω; then 4 B (time?). Sequence: weight+impedance (50 kHz, not final) -> mass 0 + impedance
  (250 kHz, final) | weight without impedance (socks, final) | all zero (stepped off).
- Product ids: S400 MJTZC01YM 0x30D9 0x3BD5 0x48CF 0x4FC2; S200 MJTZC02YM 0x45C9 0x4C04 0x4DCB; S400 Pro MJTZC03YM 0x4B05 0x78BD.
- Test vectors [X] (service data, MAC, key -> values): see `xiaomi_test.go`.

## Bluetooth SIG standard scales (driver `sigscale`: Beurer BF 105/500/600/720/850/950/1000, Sanitas SBF 72/73/76/77, ...)

- Weight Measurement 0x2A9D (indicate): flags u8 (bit0 imperial, bit1 timestamp, bit2 user id, bit3 BMI+height),
  weight u16 LE 0.005 kg (0.01 lb), timestamp 7 B (year LE, m, d, h, min, s), user id u8 (0xFF unknown), BMI u16 0.1,
  height u16 0.001 m. Weight 0xFFFF = n/a. Example `0e1c43d00708010e191001f6004e07` 85.90 kg, user 1.
- Body Composition Measurement 0x2A9C (indicate): flags u16 LE, body fat u16 0.1 % (0xFFFF failed), then in bit order:
  0 units, 1 timestamp (7), 2 user id (1), 3 BMR kJ (2), 4 muscle % (2), 5 muscle mass (2), 6 fat-free mass (2),
  7 soft lean mass (2), 8 body water mass (2), 9 impedance u16 0.1 Ω, 10 weight (2), 11 height (2), 12 multiple packets.
  Beurer sends impedance: BF788 `9803f30096238901 4042fa2f550f` -> flags 0x0398, fat 24.3 %, impedance 392.5 Ω [B].
- User Data Service 0x181C, User Control Point 0x2A9F (write + indicate): 01 register(consent u16) -> `20 01 01 idx`;
  02 consent(idx, code u16) -> `20 02 01` ok / `20 02 05` not authorised; 03 delete; 04 list. Results: 01 ok, 04 failed
  (full), 05 not authorised. After registering: consent, then write DOB 0x2A85 (u16 y, m, d), gender 0x2A8C (0 m, 1 f),
  height 0x2A8E (cm), vendor activity, Database Change Increment 0x2A99 (u32 LE, +1). Current Time 0x2A2B
  (y u16, m, d, h, min, s, dow 1-7, 0, 0) written on connect. BF720 family needs bonding (macOS pairs on demand).
  A user that never weighed in shows "U -" and receives nothing; "take measurement" (vendor char, write 00 after
  consent) makes the scale measure the person on it for the consented user.
- Vendor service: 0xFFFF (chars 0x0001 user list, 0x0004 activity, 0x0006 take measurement; BF105/720/950/1000,
  SBF72/73/76/77, BF915) or 0xFFF0 (0xFFF2 user list, 0xFFF3 activity, 0xFFF4 take measurement; BF600/850); BF500 0xFFFF
  with 0xFFF1/0xFFF2/0xFFF4. Sources disagree for BF720 -> discover at runtime.
- Names: bf105 bf500 bf600 bf720 bf788 bf850 bf915 bf950 bf1000 sbf72 sbf73 sbf76 sbf77; generic: advertises 0x181D/0x181B/0x181C.

## Old Beurer / Sanitas protocol (BF700/710/800, RT-Libra, Sanitas SBF70, Silvercrest SBF75) (driver `beurerold`)

Source [O] `BeurerSanitasHandler.kt` (facts only). Service 0xFFE0, characteristic 0xFFE1 (notify + write with response).
Start byte `sb`: 0xF7 for BF700/800 and RT-Libra (names `bf-700`, `bf-800`, `rt-libra`, `libra-b/w`), 0xE7 for BF710, SBF70, SBF75,
`AICDSCALE1`; the low nibble becomes 6 (init), 9 (set time), A (disconnect, never sent). No checksum, numbers big endian.

- Host: init `[sb&F0|6, 01]` (scale answers with a frame starting with that byte), set time `[sb&F0|9, unix u32 BE]`,
  status `4F + 8x00` (answer `F0 4F`: [7] unit 1 kg / 2 lb / 4 st), set unit `4D 01`, user list `33`, user add
  `31 UID(8) nick(3) year-1900 month(0-11) day height_cm (0x80 male | activity 1-5)`, measure `40 UID`, delete saved `43 UID`,
  ack of a multi-part frame `F1 cmd count index` (echo of the frame's bytes 1..3).
- Scale: `F0 <cmd> <result> ...` (result 0 = ok; list: [4] count, [5] max users), `34 count index UID(8) name(3) year-1900`
  (one per user, each acked), `58 flag weight u16 BE` (live, 50 g), `59 count index` multi-part measurement: part 1 = header with
  the UID, parts 2.. = record bytes from [4].
- Record: [0..3] time (bit 31 masked), [4..5] weight x 50 g, [6..7] impedance Ohm, [8..9] fat, [10..11] water, [12..13] muscle (x0.1 %),
  [14..15] bone x 50 g.
- Zygos registers ONE user (nick `ZYG`, uid = max(existing, 99)+1, neutral profile 1990-01-01, 170 cm, male), asks it to measure, takes
  the first full record and deletes the scale's stored copy. Stored measurements of other users are left alone.

## Renpho / QN (Yolanda) (driver `qnscale`)

- Recognise: names `QN-Scale*`, `Renpho-Scale*`; manufacturer company 0xFFFF (or 0x01A8); services FFE0 / FFF0 (+ AE00).
- GATT type 1: FFE0 with FFE1 notify, FFE2 indicate (stored records), FFE3 write, FFE4 write (time). Type 2: FFF0 with
  FFF1 notify, FFF2 write. Frames `op, len, proto, ..., cs`, cs = low byte of the sum of the earlier bytes; echo proto
  (frame[2] of the scale's frames).
- Flow: subscribe -> scale 0x12 (info; [10] bit0 set = weight /100 else /10) -> host `13 09 <proto> 01 10 00 00 00 <cs>`
  (kg) -> scale 0x14 -> host `20 08 <proto> <secs since 2000-01-01 u32 LE> <cs>` (epoch disputed; only the scale's
  own clock) -> scale 0x21 (len 4 basic: nothing; extended VA proto 0xFF: profile `A0 0D 02 FE FF EE <sex> <age>
  <height mm u16 BE> 04 02 <cs>` or it stores offline) -> 0x10 measurement frames -> host `1F 05 <proto> 10 <cs>`, disconnect.
- AE00 (JieLi) units first send `00 || challenge[16]` on AE02 and need `01 || E1(...)` on AE01 (SAFER+): NOT implemented.
- 0x10 classic (len 0x0b): [3..4] weight BE / divisor, [5] 00 settling / 0x11 stable, BIA running / 01 final,
  [6..7] r1, [8..9] r2 BE (Ω). VA (len 0x0e/0x0f): [3] slot, [4] 0 measuring / 1 stable / 2 final, [5..6] weight BE /100,
  [7..8] r1, [9..10] r2, [11..12] scale's fat x10. Scrambled resistance on some VA units (swap bits 0<->4, 3<->5): not handled.
- Examples: `100b151c660101fa01ee9d` 72.70 kg r1 506 r2 494 [R]; `100bff181a0101f601f73c` 61.70 kg [B];
  `100eff0102212001f501f300f13c` 84.80 kg r1 501 r2 499 [B]; end command `1f05151049`.

## Renpho / Lefu "55 AA" (newer ES-CS20M / Elis 1, ES-32MD) (driver `qnscale`, protocol lefu)

- Advertisement: manufacturer company 0x1A10, payload `00 04 <model u16 BE> <MAC 6> ...`; names `es-cs20m`, `es-32md`;
  service 0x1A10. GATT 0x1A10: 0x2A10 notify, 0x2A11 write (with response).
- Frame `55 AA cmd len(u16 BE) payload cs` (cs = low byte of the sum). Basic units need no writes (optionally
  `55aa9000040100000094` = kg). Notifications: 0x11 status ([0] 1 on / 0 off), 0x14 measurement: payload [0] status
  (low nibble 1 = final), [1..4] weight u32 BE /100, [5..6] resistance Ω (final only); 0x18 extended final:
  [0] status, [2] slot, [3..6] weight /100, [7..8] Ω, [9..10] BMI, [11..12] fat.
  (Offsets here are within the payload, i.e. frame offset - 5.) Done on a final 0x14/0x18 or 0x11 power-off.
- Examples [R]: `55aa14000701000023b903110b` 91.45 kg 785 Ω final; `55aa18000d01010100001ec301df00ef00ecc3`
  78.75 kg 479 Ω; [B] `55aa14000700000036560000a6` 139.10 kg settling.
