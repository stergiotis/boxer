package cbor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math"
	"net/netip"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
)

type MajorTypeE uint8

const MajorTypePositiveInt MajorTypeE = 0
const MajorTypeNegativeInt MajorTypeE = 1
const MajorTypeByteString MajorTypeE = 2
const MajorTypeUtf8String MajorTypeE = 3
const MajorTypeArray MajorTypeE = 4
const MajorTypeMap MajorTypeE = 5
const MajorTypeTag MajorTypeE = 6
const MajorTypeFloatOrSimple MajorTypeE = 7

type EncoderWriterI interface {
	io.ByteWriter
	io.Writer
	io.StringWriter
}

type Encoder struct {
	w          EncoderWriterI
	hasher     hash.Hash
	hashBuffer *bytes.Buffer
	scratch8   []byte
	flushLimit int
}

var _ BasicEncoderI = (*Encoder)(nil)
var _ IndefiniteContainerEncoderI = (*Encoder)(nil)
var _ HashingEncoderI = (*Encoder)(nil)

func NewEncoder(w EncoderWriterI, hasher hash.Hash) *Encoder {
	flushLimit := 512 / 8
	if hasher != nil {
		flushLimit = hasher.BlockSize()
	}
	return &Encoder{
		w:          w,
		hashBuffer: bytes.NewBuffer(make([]byte, 0, 128)),
		hasher:     hasher,
		flushLimit: flushLimit,
		scratch8:   make([]byte, 8),
	}
}

func (inst *Encoder) Reset() {
	if inst.hasher != nil {
		inst.hashBuffer.Reset()
		inst.hasher.Reset()
	}
}

// SetHasher starts hashing afresh with hasher. Bytes the previous hasher had
// buffered but not yet taken belong to the previous hash and are dropped,
// not carried into the new one. Passing nil disables hashing.
func (inst *Encoder) SetHasher(hasher hash.Hash) {
	inst.hasher = hasher
	inst.hashBuffer.Reset()
	if hasher != nil {
		inst.hasher.Reset()
		inst.flushLimit = hasher.BlockSize()
	} else {
		inst.flushLimit = 512 / 8
	}
}
func (inst *Encoder) SetWriter(w EncoderWriterI) {
	inst.w = w
}

func (inst *Encoder) EncodeUint(val uint64) (int, error) {
	return inst.encodeHead(MajorTypePositiveInt, val)
}

func (inst *Encoder) EncodeInt(val int64) (int, error) {
	if val >= 0 {
		return inst.encodeHead(MajorTypePositiveInt, uint64(val))
	} else {
		return inst.encodeHead(MajorTypeNegativeInt, uint64(-1-val))
	}
}

func (inst *Encoder) encodeHead(majorType MajorTypeE, val uint64) (int, error) {
	if val < 24 {
		return inst.encodeHeadSmall(majorType, uint8(val))
	} else if val <= 255 {
		return inst.encodeHead8Bit(majorType, uint8(val))
	} else if val <= 65535 {
		return inst.encodeHead16Bit(majorType, uint16(val))
	} else if val <= 4294967295 {
		return inst.encodeHead32Bit(majorType, uint32(val))
	} else {
		return inst.encodeHead64Bit(majorType, val)
	}
}

func (inst *Encoder) EncodeByteSlice(b []byte) (n int, err error) {
	if b == nil {
		err = eh.Errorf("byte slice may not be nil")
		return
	}
	l := len(b)
	n, err = inst.encodeHead(MajorTypeByteString, uint64(l))
	if err != nil {
		return
	}
	return inst.writeBytes(b, n)
}

func (inst *Encoder) EncodeString(str string) (n int, err error) {
	l := len(str)
	n, err = inst.encodeHead(MajorTypeUtf8String, uint64(l))
	if err != nil {
		return
	}
	return inst.writeString(str, n)
}

func (inst *Encoder) EncodeArrayDefinite(length uint64) (n int, err error) {
	return inst.encodeHead(MajorTypeArray, length)
}

func (inst *Encoder) EncodeMapDefinite(length uint64) (n int, err error) {
	return inst.encodeHead(MajorTypeMap, length)
}

func (inst *Encoder) EncodeArrayIndefinite() (n int, err error) {
	return inst.writeSingleByte(0x9f, 0)
}

func (inst *Encoder) EncodeMapIndefinite() (n int, err error) {
	return inst.writeSingleByte(0xbf, 0)
}

func (inst *Encoder) EncodeBreak() (n int, err error) {
	return inst.writeSingleByte(0xff, 0)
}

func (inst *Encoder) EncodeBool(val bool) (n int, err error) {
	if val {
		return inst.writeSingleByte(0xf5, 0)
	} else {
		return inst.writeSingleByte(0xf4, 0)
	}
}
func (inst *Encoder) EncodeFloat32(val float32) (n int, err error) {
	n, err = inst.encodeHeadSmall(MajorTypeFloatOrSimple, 26)
	if err != nil {
		return
	}
	binary.BigEndian.PutUint32(inst.scratch8[:4], math.Float32bits(val))
	return inst.writeBytes(inst.scratch8[:4], n)
}
func (inst *Encoder) EncodeFloat64(val float64) (n int, err error) {
	n, err = inst.encodeHeadSmall(MajorTypeFloatOrSimple, 27)
	if err != nil {
		return
	}
	binary.BigEndian.PutUint64(inst.scratch8[:8], math.Float64bits(val))
	return inst.writeBytes(inst.scratch8[:8], n)
}

func (inst *Encoder) EncodeNil() (n int, err error) {
	return inst.writeSingleByte(0xf6, 0)
}

func (inst *Encoder) EncodeCborPayload(val []byte) (n int, err error) {
	n, err = inst.EncodeTag8(TagEncodedCBORSequence)
	if err != nil {
		return
	}
	var u int
	u, err = inst.EncodeByteSlice(val)
	n += u
	return
}
func (inst *Encoder) EncodeJsonPayload(val []byte) (n int, err error) {
	n, err = inst.TagUint16(TagEmbeddedJSON)
	if err != nil {
		return
	}
	var u int
	u, err = inst.EncodeByteSlice(val)
	n += u
	return
}

// EncodeTimeUTC encodes val as a tagged epoch time.
//
// Whole-second values use tag 1 (RFC 8949 §3.4.2) carrying an integer count
// of seconds.
//
// Sub-second values cannot use tag 1. Its content is defined as *seconds*,
// and no tag-1-admissible number carries a present-day nanosecond timestamp
// losslessly: float64's step at ~1.75e18 is 256 ns, so distinct timestamps
// collide. Those use tag 1001 (RFC 9581 §3.2) instead — a map pairing the
// integer second base under key 1 with the nanosecond fraction to add under
// key -9. Go's Unix()/Nanosecond() split matches that "add the fraction to
// the base" rule exactly: Nanosecond() is always in [0,1e9) and Unix() is
// the floored second, so the pair stays exact before the epoch too.
//
// Splitting on the fraction keeps whole-second output byte-identical to
// what this function has always produced, so only sub-second values — the
// ones that were being encoded wrongly — change representation.
func (inst *Encoder) EncodeTimeUTC(val time.Time) (n int, err error) {
	val = val.UTC()
	ns := val.Nanosecond()
	if ns == 0 {
		n, err = inst.EncodeTagSmall(TagEpochDateTimeNumber)
		if err != nil {
			return
		}
		var u int
		u, err = inst.EncodeInt(val.Unix())
		n += u
		return
	}

	n, err = inst.EncodeTag16(TagExtendedTime)
	if err != nil {
		return
	}
	var u int
	// Keys 1 and -9 encode as 0x01 and 0x28, so this order is also the
	// deterministic-encoding order of RFC 8949 §4.2.1.
	u, err = inst.EncodeMapDefinite(2)
	n += u
	if err != nil {
		return
	}
	u, err = inst.EncodeUint(1)
	n += u
	if err != nil {
		return
	}
	u, err = inst.EncodeInt(val.Unix())
	n += u
	if err != nil {
		return
	}
	u, err = inst.EncodeInt(-9)
	n += u
	if err != nil {
		return
	}
	u, err = inst.EncodeUint(uint64(ns))
	n += u
	return
}

func (inst *Encoder) EncodeIpAddr(val netip.Addr) (n int, err error) {
	if val.Is4() {
		n, err = inst.EncodeTag8(TagIPv4)
	} else {
		n, err = inst.EncodeTag8(TagIPv6)
	}
	if err != nil {
		return
	}
	var u int
	u, err = inst.EncodeByteSlice(val.AsSlice())
	n += u
	return
}

func (inst *Encoder) writeSingleByte(b byte, bytesWrittenBefore int) (n int, err error) {
	if inst.hasher != nil {
		err = inst.hashBuffer.WriteByte(b)
		if err != nil {
			err = eh.Errorf("unable to write byte to internal hashing buffer: %w", err)
			return
		}
		// TODO good practice? check bytesWrittenBefore? random?
		err = inst.flushHashBuffer(false)
		if err != nil {
			err = eh.Errorf("unable to flush internal hashing buffer: %w", err)
			return
		}
	}
	err = inst.w.WriteByte(b)
	if err != nil {
		return bytesWrittenBefore, err
	}
	return bytesWrittenBefore + 1, nil
}

func (inst *Encoder) writeBytes(b []byte, bytesWrittenBefore int) (n int, err error) {
	if inst.hasher != nil {
		err = inst.flushHashBuffer(true)
		if err != nil {
			return
		}
		if inst.hasher != nil {
			_, err = inst.hasher.Write(b)
			if err != nil {
				err = eh.Errorf("unable to write byte to internal hashing buffer: %w", err)
				return
			}
		}
	}
	var u int
	n = bytesWrittenBefore
	u, err = inst.w.Write(b)
	n += u
	return
}

func (inst *Encoder) writeString(s string, bytesWrittenBefore int) (n int, err error) {
	if inst.hasher != nil {
		err = inst.flushHashBuffer(false)
		if err != nil {
			return
		}
		_, err = inst.hashBuffer.WriteString(s)
		if err != nil {
			err = eh.Errorf("unable to write byte to internal hashing buffer: %w", err)
			return
		}
		err = inst.flushHashBuffer(false)
		if err != nil {
			return
		}
	}
	var u int
	n = bytesWrittenBefore
	u, err = inst.w.WriteString(s)
	n += u
	return
}

func (inst *Encoder) flushHashBuffer(force bool) (err error) {
	buf := inst.hashBuffer
	if !force && buf.Len() < inst.flushLimit {
		return
	}
	_, err = inst.hasher.Write(buf.Bytes())
	if err != nil {
		return eh.Errorf("unable to flush internal hashing buffer: %w", err)
	}
	buf.Reset()
	return nil
}

var ErrNoHasher = errors.New("no hasher")

func (inst *Encoder) Hash(b []byte) (hash []byte, err error) {
	if inst.hasher == nil {
		err = ErrNoHasher
		return
	}
	err = inst.flushHashBuffer(true)
	if err != nil {
		err = eh.Errorf("unable to calculate hash: %w", err)
		return
	}
	hash = inst.hasher.Sum(b)
	return
}

func (inst *Encoder) encodeHeadSmall(majorType MajorTypeE, val uint8) (int, error) {
	return inst.writeSingleByte(uint8(majorType)<<5|val, 0)
}
func (inst *Encoder) EncodeTagSmall(val TagSmall) (int, error) {
	return inst.encodeHeadSmall(6, uint8(val))
}

func (inst *Encoder) encodeHead8Bit(majorType MajorTypeE, val uint8) (n int, err error) {
	n, err = inst.writeSingleByte(uint8(majorType)<<5|24, 0)
	if err != nil {
		return
	}

	return inst.writeSingleByte(val, n)
}
func (inst *Encoder) EncodeTag8(val TagUint8) (int, error) {
	return inst.encodeHead8Bit(MajorTypeTag, uint8(val))
}
func (inst *Encoder) EncodeTag16(val TagUint16) (int, error) {
	return inst.encodeHead16Bit(MajorTypeTag, uint16(val))
}
func (inst *Encoder) EncodeTag32(val TagUint32) (int, error) {
	return inst.encodeHead32Bit(MajorTypeTag, uint32(val))
}
func (inst *Encoder) EncodeTag64(val TagUint64) (int, error) {
	return inst.encodeHead64Bit(MajorTypeTag, uint64(val))
}

func (inst *Encoder) encodeHead16Bit(majorType MajorTypeE, val uint16) (n int, err error) {
	n, err = inst.writeSingleByte(uint8(majorType)<<5|25, 0)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>8), n)
	if err != nil {
		return
	}

	return inst.writeSingleByte(byte(val), n)
}
func (inst *Encoder) TagUint16(val TagUint16) (int, error) {
	return inst.encodeHead16Bit(MajorTypeTag, uint16(val))
}

func (inst *Encoder) encodeHead32Bit(majorType MajorTypeE, val uint32) (n int, err error) {
	n, err = inst.writeSingleByte(uint8(majorType)<<5|26, 0)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>24), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>16), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>8), n)
	if err != nil {
		return
	}

	return inst.writeSingleByte(byte(val), n)
}
func (inst *Encoder) TagUint32(val TagUint32) (int, error) {
	return inst.encodeHead32Bit(MajorTypeTag, uint32(val))
}

func (inst *Encoder) encodeHead64Bit(majorType MajorTypeE, val uint64) (n int, err error) {
	n, err = inst.writeSingleByte(uint8(majorType)<<5|27, 0)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>56), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>48), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>40), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>32), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>24), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>16), n)
	if err != nil {
		return
	}

	n, err = inst.writeSingleByte(byte(val>>8), n)
	if err != nil {
		return
	}

	return inst.writeSingleByte(byte(val), n)
}
func (inst *Encoder) TagUint64(val TagUint64) (int, error) {
	return inst.encodeHead64Bit(MajorTypeTag, uint64(val))
}
