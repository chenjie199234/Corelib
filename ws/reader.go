package ws

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
	"net"
	"time"
)

// 0                   1                   2                   3
// 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
// +-+-+-+-+-------+-+-------------+-----------------------------+
// |F|R|R|R| opcode|M| Payload len |  Extended payload length    |
// |I|S|S|S|  (4)  |A|     (7)     |           (16/64)           |
// |N|V|V|V|       |S|             |  if payload len==126/127)   |
// | |1|2|3|       |K|             |                             |
// +-+-+-+-+-------+-+-------------+ - - - - - - - - - - - - - - +
// |   Extended payload length continued, if payload len == 127  |
// + - - - - - - - - - - - - - - - +-----------------------------+
// |                               |Masking-key, if MASK set to 1|
// +-------------------------------+-----------------------------+
// | Masking-key (continued)       |          Payload Data       |
// +-------------------------------- - - - - - - - - - - - - - - +
// :                     Payload Data continued ...              :
// + - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - +
// |                     Payload Data continued ...              |
// +-------------------------------------------------------------+

func decodeFirstSecond(reader *bufio.Reader, conn net.Conn, readtimeout, idletimeout time.Duration) (fin, rsv1, rsv2, rsv3 bool, opcode OPCode, mask bool, payloadlen uint32, e error) {
	var b byte
	b, e = reader.ReadByte()
	if e != nil {
		return
	}
	if b&_FIN > 0 {
		fin = true
	}
	if b&_RSV1 > 0 {
		rsv1 = true
		e = ErrProtocol
		return
	}
	if b&_RSV2 > 0 {
		rsv2 = true
		e = ErrProtocol
		return
	}
	if b&_RSV3 > 0 {
		rsv3 = true
		e = ErrProtocol
		return
	}
	opcode = OPCode(b & 0b00001111)
	if opcode != _CONTINUE && opcode != _TEXT && opcode != _BINARY && opcode != _CLOSE && opcode != _PING && opcode != _PONG {
		e = ErrMsgType
		return
	}
	if opcode.IsControl() && !fin {
		// RFC 6455: All control frames MUST have a payload length of 125 bytes or less and MUST NOT be fragmented.
		e = ErrMsgFin
		return
	}
	if readtimeout > 0 {
		conn.SetReadDeadline(time.Now().Add(readtimeout))
	} else if idletimeout > 0 {
		//clean the idletimeout
		conn.SetReadDeadline(time.Time{})
	}
	b, e = reader.ReadByte()
	if e != nil {
		return
	}
	if b&_MASK > 0 {
		mask = true
	}
	payloadlen = uint32(b & 0b01111111)
	if opcode.IsControl() && payloadlen > 125 {
		// RFC 6455: All control frames MUST have a payload length of 125 bytes or less and MUST NOT be fragmented.
		e = ErrMsgLarge
	}
	return
}

// RFC 6455: all message from client to server must be masked
//
// idletimeout will not be refreshed if the message is a control message
// readtimeout start from read the first byte in this message until the whole message be readed
//
// Warning!
// Don't keep and reuse the []byte data in handler
// It will be changed when next message coming
// copy it if you need to keep and reuse
//
// example:
// var conn net.Conn
// ... get the client conn
// reader := bufio.NewReader(conn)
// Read(reader, conn)
func Read(reader *bufio.Reader, conn net.Conn, readtimeout, idletimeout time.Duration, maxmsglen uint32, mustmask bool, handler func(OPCode, []byte) (readmore bool)) error {
	//clean first
	conn.SetReadDeadline(time.Time{})
	code := _CONTINUE
	//buf[:8] is a cache,used to read some control bytes
	//buf[8:] is the real message
	var buf []byte
	var idleDeadline time.Time
	for {
		if idletimeout > 0 {
			if idleDeadline.IsZero() {
				idleDeadline = time.Now().Add(idletimeout)
			}
			conn.SetReadDeadline(idleDeadline)
		} else if readtimeout > 0 {
			//clean the last message's readtimeout
			conn.SetReadDeadline(time.Time{})
		}
		fin, _, _, _, curcode, mask, payloadlen, e := decodeFirstSecond(reader, conn, readtimeout, idletimeout)
		if e != nil {
			return e
		}
		if mustmask && !mask {
			return ErrMsgMask
		}
		if !curcode.IsControl() {
			if code == _CONTINUE {
				if curcode == _CONTINUE {
					return ErrMsgType
				}
				code = curcode
			} else if curcode != _CONTINUE {
				return ErrMsgType
			}
		}
		if buf == nil {
			buf = make([]byte, 8, 256)
		}
		switch payloadlen {
		case 127:
			if _, e := io.ReadFull(reader, buf[:8]); e != nil {
				return e
			}
			tmplen := binary.BigEndian.Uint64(buf[:8])
			if tmplen > math.MaxUint32 {
				return ErrMsgLarge
			}
			payloadlen = uint32(tmplen)
		case 126:
			if _, e := io.ReadFull(reader, buf[:2]); e != nil {
				return e
			}
			payloadlen = uint32(binary.BigEndian.Uint16(buf[:2]))
		}
		if payloadlen > maxmsglen || (!curcode.IsControl() && len(buf) > 8 && len(buf)-8+int(payloadlen) > int(maxmsglen)) {
			return ErrMsgLarge
		}
		if mask {
			if _, e := io.ReadFull(reader, buf[:4]); e != nil {
				return e
			}
		}
		if payloadlen > 0 {
			factor := 1
			for len(buf)+int(payloadlen) > cap(buf)*factor {
				//need more cap
				factor++
			}
			if factor > 1 {
				tmp := make([]byte, len(buf)+int(payloadlen), cap(buf)*factor)
				copy(tmp, buf)
				buf = tmp
			} else {
				buf = buf[:len(buf)+int(payloadlen)]
			}
			if _, e := io.ReadFull(reader, buf[len(buf)-int(payloadlen):]); e != nil {
				return e
			}
		}
		if mask && payloadlen > 0 {
			domask(buf[len(buf)-int(payloadlen):], buf[:4])
		}
		if curcode.IsControl() {
			if !handler(curcode, buf[len(buf)-int(payloadlen):]) {
				return nil
			}
			buf = buf[:len(buf)-int(payloadlen)]
		} else if fin {
			if !handler(code, buf[8:]) {
				return nil
			}
			if len(buf) >= 4096 {
				buf = nil
			} else {
				buf = buf[:8]
			}
			code = _CONTINUE
			idleDeadline = time.Time{}
		}
	}
}
