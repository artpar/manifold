package ooxml

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const UTF8BOM = "\xef\xbb\xbf"

var encodingAttribute = regexp.MustCompile(`[ \t\r\n]encoding[ \t\r\n]*=[ \t\r\n]*(?:"([^"]*)"|'([^']*)')`)

// NormalizeUTF16 returns UTF-8 XML for a BOM-marked UTF-16 part. Other input
// keeps its original bytes, including a UTF-8 BOM. A caller that edits a
// normalized part must use offsets measured against the normalized bytes.
func NormalizeUTF16(data []byte) ([]byte, error) {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return data, nil
	}
	source := data[2:]
	if len(source)%2 != 0 {
		return nil, errors.New("odd-length UTF-16 XML")
	}
	if len(source) >= 2 && order.Uint16(source) == 0xfeff {
		return nil, errors.New("repeated XML byte order mark")
	}
	decoded := make([]byte, 0, len(source)/2)
	for len(source) > 0 {
		r := rune(order.Uint16(source))
		source = source[2:]
		if utf16.IsSurrogate(r) {
			if len(source) < 2 {
				return nil, errors.New("unpaired surrogate in UTF-16 XML")
			}
			r = utf16.DecodeRune(r, rune(order.Uint16(source)))
			if r == utf8.RuneError {
				return nil, errors.New("unpaired surrogate in UTF-16 XML")
			}
			source = source[2:]
		}
		decoded = utf8.AppendRune(decoded, r)
	}

	// Retain the declaration and its other attributes when emitting UTF-8.
	if len(decoded) <= 5 || !bytes.HasPrefix(decoded, []byte("<?xml")) || !strings.ContainsRune(" \t\r\n", rune(decoded[5])) {
		return decoded, nil
	}
	end := bytes.Index(decoded, []byte("?>"))
	if end < 0 {
		return decoded, nil // The XML decoder reports the incomplete declaration.
	}
	match := encodingAttribute.FindSubmatchIndex(decoded[:end])
	if match == nil {
		return decoded, nil
	}
	start, stop := match[2], match[3]
	if start < 0 {
		start, stop = match[4], match[5]
	}
	if encoding := string(decoded[start:stop]); !strings.EqualFold(encoding, "UTF-16") {
		return nil, fmt.Errorf("UTF-16 XML byte order mark conflicts with encoding %q", encoding)
	}
	copy(decoded[start:], "UTF-8")
	copy(decoded[start+len("UTF-8"):], decoded[stop:])
	return decoded[:len(decoded)-1], nil
}

// NewDecoder provides the shared OOXML encoding behavior for token readers.
func NewDecoder(data []byte) *xml.Decoder {
	normalized, err := NormalizeUTF16(data)
	if err != nil {
		return xml.NewDecoder(xmlReadError{err})
	}
	return xml.NewDecoder(bytes.NewReader(normalized))
}

type xmlReadError struct{ err error }

func (r xmlReadError) Read([]byte) (int, error) { return 0, r.err }
