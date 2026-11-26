package pulse

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestTXTWireFormat(t *testing.T) {
	// DNS header, _release.dnspulse.test., TXT/IN question, then one answer
	// with a compressed owner, TTL 60 and the single string "version=42".
	query := decodeHex(t, "beef00000001000000000000085f72656c6561736508646e7370756c736504746573740000100001")
	answer := decodeHex(t, "beef84000001000100000000085f72656c6561736508646e7370756c736504746573740000100001c00c001000010000003c000b0a76657273696f6e3d3432")
	if got := txtQuery(0xbeef); !bytes.Equal(got, query) {
		t.Fatalf("query = %x, want %x", got, query)
	}
	if got := txtResponse(query, record{version: 42, ttl: 60}); !bytes.Equal(got, answer) {
		t.Fatalf("response = %x, want %x", got, answer)
	}
	value, ttl, err := readTXT(answer, 0xbeef)
	if err != nil || value != "version=42" || ttl != 60 {
		t.Fatalf("decoded answer = %q, ttl=%d, err=%v", value, ttl, err)
	}
	for n := range answer {
		if _, _, err := readTXT(answer[:n], 0xbeef); err == nil {
			t.Fatalf("accepted truncated response with %d bytes", n)
		}
	}
	for _, tc := range []struct {
		name   string
		offset int
		value  byte
	}{
		{"ID mismatch", 0, 0},
		{"not authoritative", 2, 0x80},
		{"truncation flag", 2, 0x86},
		{"server failure", 3, 2},
		{"wrong question name", 13, 'x'},
		{"wrong answer owner", len(query) + 1, 13},
		{"wrong answer type", len(query) + 3, 1},
		{"wrong TXT string length", len(query) + 12, 0xff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := bytes.Clone(answer)
			packet[tc.offset] = tc.value
			if _, _, err := readTXT(packet, 0xbeef); err == nil {
				t.Fatal("accepted invalid answer")
			}
		})
	}
}

func decodeHex(t *testing.T, value string) []byte {
	t.Helper()
	packet, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return packet
}
