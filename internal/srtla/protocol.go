// Package srtla implements an SRTLA receiver: it accepts SRT traffic that a
// bonding sender (Moblin, BELABOX, …) spreads over several network links,
// merges it into one SRT connection towards an SRT server and returns the
// server's answers over the links.
//
// Wire format (all integers big endian):
//
//	keepalive  0x9000 [+ optional payload]  sender -> receiver, echoed back unchanged
//	ack        0x9100 0x0000 + N x uint32   receiver -> sender, SRT sequence numbers seen on that link
//	reg1       0x9200 + 256 byte id         sender proposes a group id (first half is used)
//	reg2       0x9201 + 256 byte id         receiver answers with the full group id /
//	                                        sender registers a link for that group
//	reg3       0x9202                       receiver confirms a link
//	reg_err    0x9210                       registration refused (try again later)
//	reg_ngp    0x9211                       unknown group, sender must start over with reg1
//	reg_nak    0x9212                       registration refused
//
// Everything else is plain SRT and gets passed through.
package srtla

import "encoding/binary"

const (
	typeKeepalive uint16 = 0x9000
	typeAck       uint16 = 0x9100
	typeReg1      uint16 = 0x9200
	typeReg2      uint16 = 0x9201
	typeReg3      uint16 = 0x9202
	typeRegErr    uint16 = 0x9210
	typeRegNGP    uint16 = 0x9211
	typeRegNAK    uint16 = 0x9212

	srtCtrlACK uint16 = 0x8002
	srtCtrlNAK uint16 = 0x8003

	// IDLen is the length of a group id.
	IDLen = 256

	// ackEvery is the number of SRT data packets a link has to deliver
	// before the receiver confirms them to the sender.
	ackEvery = 10

	// srtHeaderLen is the minimum size of an SRT packet.
	srtHeaderLen = 16
)

func pktType(b []byte) uint16 {
	if len(b) < 2 {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}

// isSRTLAControl reports whether the packet belongs to the SRTLA layer
// (and must therefore never reach the SRT server).
func isSRTLAControl(t uint16) bool {
	return t >= 0x9000 && t < 0xF000
}

// isSRTData reports whether the packet is an SRT data packet
// (first bit of the header is 0).
func isSRTData(b []byte) bool {
	return len(b) >= srtHeaderLen && b[0]&0x80 == 0
}

func makeCtrl(t uint16) []byte {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, t)
	return b
}

func makeReg2(id *[IDLen]byte) []byte {
	b := make([]byte, 2+IDLen)
	binary.BigEndian.PutUint16(b, typeReg2)
	copy(b[2:], id[:])
	return b
}

func makeAck(seqs []uint32) []byte {
	b := make([]byte, 4+4*len(seqs))
	binary.BigEndian.PutUint16(b, typeAck)
	for i, s := range seqs {
		binary.BigEndian.PutUint32(b[4+4*i:], s)
	}
	return b
}
