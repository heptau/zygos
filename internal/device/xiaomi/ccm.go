package xiaomi

import (
	"crypto/aes"
	"crypto/subtle"
	"errors"
)

// openCCM decrypts and authenticates AES-128-CCM (RFC 3610) with a 12-byte
// nonce (L = 3) and a 4-byte tag, the MiBeacon v4/v5 parameters. The standard
// library has no CCM; this is the textbook construction.
func openCCM(key, nonce, ciphertext, tag, aad []byte) ([]byte, error) {
	const tagLen, l = 4, 3
	if len(key) != 16 || len(nonce) != 15-l || len(tag) != tagLen || len(ciphertext) >= 1<<(8*l) {
		return nil, errors.New("ccm: bad parameters")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// Counter blocks A_i = flags(L-1) || nonce || i.
	ctr := func(i int) []byte {
		a := make([]byte, 16)
		a[0] = l - 1
		copy(a[1:], nonce)
		a[13], a[14], a[15] = byte(i>>16), byte(i>>8), byte(i)
		return a
	}
	plain := make([]byte, len(ciphertext))
	ks := make([]byte, 16)
	for i := 0; i*16 < len(ciphertext); i++ {
		block.Encrypt(ks, ctr(i+1))
		for j := 0; j < 16 && i*16+j < len(ciphertext); j++ {
			plain[i*16+j] = ciphertext[i*16+j] ^ ks[j]
		}
	}
	// CBC-MAC over B0 || len(aad) || aad (padded) || plaintext (padded).
	b0 := make([]byte, 16)
	b0[0] = byte((tagLen-2)/2)<<3 | (l - 1)
	if len(aad) > 0 {
		b0[0] |= 0x40
	}
	copy(b0[1:], nonce)
	n := len(plain)
	b0[13], b0[14], b0[15] = byte(n>>16), byte(n>>8), byte(n)
	mac := make([]byte, 16)
	block.Encrypt(mac, b0)
	feed := func(data []byte) {
		for i := 0; i < len(data); i += 16 {
			for j := 0; j < 16 && i+j < len(data); j++ {
				mac[j] ^= data[i+j]
			}
			block.Encrypt(mac, mac)
		}
	}
	if len(aad) > 0 {
		if len(aad) >= 0xFF00 {
			return nil, errors.New("ccm: associated data too long")
		}
		feed(append([]byte{byte(len(aad) >> 8), byte(len(aad))}, aad...))
	}
	feed(plain)
	s0 := make([]byte, 16)
	block.Encrypt(s0, ctr(0))
	want := make([]byte, tagLen)
	for i := range want {
		want[i] = mac[i] ^ s0[i]
	}
	if subtle.ConstantTimeCompare(want, tag) != 1 {
		return nil, errors.New("ccm: authentication failed")
	}
	return plain, nil
}
