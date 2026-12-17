package signertest

import (
	"crypto/ed25519"
	"encoding/base32"
	"encoding/binary"
)

// stellarAddress is the Stellar account id (a "G..." strkey) of an ed25519 public key: the version
// byte for accounts, the 32 key bytes and a CRC-16 checksum, in base32 without padding.
func stellarAddress(pub ed25519.PublicKey) string {
	const versionAccount = 6 << 3
	raw := append([]byte{versionAccount}, pub...)
	crc := crc16(raw)
	raw = binary.LittleEndian.AppendUint16(raw, crc)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
}

// crc16 is CRC-16/XMODEM: polynomial 0x1021, initial value 0.
func crc16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
