package main

import "bytes"

// An Annex-B start code or slice can straddle any number of screenrecord reads.
const maxAccessUnit = 4 << 20

var annexBStart = []byte{0, 0, 0, 1}
var shortAnnexBStart = annexBStart[1:]

type annexBStream struct {
	tail []byte
	scan int
	unit []byte
	vcl  bool
}

func startCode(data []byte, from int) (offset, width int) {
	i := bytes.Index(data[from:], shortAnnexBStart)
	if i < 0 {
		return -1, 0
	}
	if i > 0 && data[from+i-1] == 0 {
		return from + i - 1, 4
	}
	return from + i, 3
}

// Encoders used here emit ordinary AVC slices in picture order. The first bit
// of their Exp-Golomb first_mb_in_slice is 1 precisely when the value is 0.
func beginsPicture(nal []byte) bool {
	if len(nal) == 0 {
		return false
	}
	switch nal[0] & 31 {
	case 6, 7, 8, 9, 10, 11:
		return true
	case 1, 2, 5:
		return len(nal) >= 2 && nal[1]&0x80 != 0
	}
	return false
}

func (s *annexBStream) finish(units *[][]byte) {
	if s.vcl {
		*units = append(*units, s.unit)
	}
	s.unit, s.vcl = nil, false
}

func (s *annexBStream) feed(data []byte) (units [][]byte, overflow bool) {
	if len(data) > maxAccessUnit || len(s.tail) > maxAccessUnit-len(data) {
		*s = annexBStream{}
		return nil, true
	}
	s.tail = append(s.tail, data...)
	at, width := startCode(s.tail, 0)
	if at < 0 {
		// Keep a possible prefix for the next read, not arbitrary preamble bytes.
		s.tail = append(s.tail[:0], s.tail[max(0, len(s.tail)-3):]...)
		s.scan = 0
		return nil, false
	}
	if at > 0 {
		s.tail = s.tail[at:]
		s.scan = 0
	}
	for {
		next, nextWidth := startCode(s.tail, max(width, s.scan-3))
		if next < 0 {
			if s.vcl && beginsPicture(s.tail[width:]) {
				s.finish(&units)
			}
			s.scan = len(s.tail)
			return units, false
		}
		nal := s.tail[width:next]
		if len(nal) > 0 {
			if s.vcl && beginsPicture(nal) {
				s.finish(&units)
			}
			if len(s.unit)+len(nal)+len(annexBStart) > maxAccessUnit {
				*s = annexBStream{}
				return nil, true
			}
			kind := nal[0] & 31
			s.vcl = s.vcl || kind >= 1 && kind <= 5
			s.unit = append(s.unit, annexBStart...)
			s.unit = append(s.unit, nal...)
		}
		s.tail, s.scan, width = s.tail[next:], 0, nextWidth
	}
}

func splitAnnexB(data []byte) [][]byte {
	var units [][]byte
	at, width := startCode(data, 0)
	for at >= 0 {
		from := at + width
		next, nextWidth := startCode(data, from)
		end := len(data)
		if next >= 0 {
			end = next
		}
		if from < end {
			units = append(units, data[from:end])
		}
		at, width = next, nextWidth
	}
	return units
}
