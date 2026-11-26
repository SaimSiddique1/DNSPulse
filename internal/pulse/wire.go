package pulse

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	headerSize = 12
	maxPacket  = 512
	typeTXT    = 16
	classIN    = 1
)

// _release.dnspulse.test. in DNS label format.
var recordName = []byte("\x08_release\x08dnspulse\x04test\x00")

func txtQuery(id uint16) []byte {
	packet := make([]byte, headerSize)
	binary.BigEndian.PutUint16(packet, id)
	binary.BigEndian.PutUint16(packet[4:], 1)
	packet = append(packet, recordName...)
	packet = binary.BigEndian.AppendUint16(packet, typeTXT)
	return binary.BigEndian.AppendUint16(packet, classIN)
}

func questionEnd(packet []byte) (int, bool) {
	nameEnd := headerSize + len(recordName)
	end := nameEnd + 4
	return end, len(packet) >= end &&
		binary.BigEndian.Uint16(packet[4:]) == 1 &&
		bytes.EqualFold(packet[headerSize:nameEnd], recordName) &&
		binary.BigEndian.Uint16(packet[nameEnd:]) == typeTXT &&
		binary.BigEndian.Uint16(packet[nameEnd+2:]) == classIN
}

func txtResponse(query []byte, served record) []byte {
	end, ok := questionEnd(query)
	if !ok || len(query) != end || binary.BigEndian.Uint16(query[2:])&^0x0100 != 0 ||
		!bytes.Equal(query[6:headerSize], []byte{0, 0, 0, 0, 0, 0}) {
		return nil
	}
	response := append([]byte(nil), query...)
	response[2] |= 0x84 // QR and AA, preserving RD.
	if served.version == 0 {
		response[3] = 2 // SERVFAIL until the initial publication.
		return response
	}

	binary.BigEndian.PutUint16(response[6:], 1)
	response = append(response, 0xc0, headerSize) // Owner points to the question name.
	response = binary.BigEndian.AppendUint16(response, typeTXT)
	response = binary.BigEndian.AppendUint16(response, classIN)
	response = binary.BigEndian.AppendUint32(response, served.ttl)
	value := fmt.Sprintf("version=%d", served.version)
	response = binary.BigEndian.AppendUint16(response, uint16(1+len(value)))
	return append(append(response, byte(len(value))), value...)
}

func readTXT(packet []byte, id uint16) (string, uint32, error) {
	if len(packet) < headerSize || len(packet) > maxPacket {
		return "", 0, fmt.Errorf("invalid DNS message size (%d bytes)", len(packet))
	}
	end, ok := questionEnd(packet)
	if !ok || binary.BigEndian.Uint16(packet) != id {
		return "", 0, errors.New("DNS response does not match the query ID or question")
	}
	flags := binary.BigEndian.Uint16(packet[2:])
	if flags&^0x0100 != 0x8400 {
		return "", 0, fmt.Errorf("expected authoritative DNS success, got flags %#04x", flags)
	}
	if !bytes.Equal(packet[6:headerSize], []byte{0, 1, 0, 0, 0, 0}) {
		return "", 0, errors.New("expected one DNS answer")
	}
	answer := packet[end:]
	switch {
	case bytes.HasPrefix(answer, []byte{0xc0, headerSize}):
		answer = answer[2:]
	case len(answer) >= len(recordName) && bytes.EqualFold(answer[:len(recordName)], recordName):
		answer = answer[len(recordName):]
	default:
		return "", 0, errors.New("unexpected DNS answer name")
	}
	if len(answer) < 11 || binary.BigEndian.Uint16(answer) != typeTXT ||
		binary.BigEndian.Uint16(answer[2:]) != classIN {
		return "", 0, errors.New("expected a TXT/IN answer")
	}
	data := answer[10:]
	if int(binary.BigEndian.Uint16(answer[8:])) != len(data) || int(data[0]) != len(data)-1 {
		return "", 0, errors.New("invalid single-string TXT data")
	}
	return string(data[1:]), binary.BigEndian.Uint32(answer[4:]), nil
}
