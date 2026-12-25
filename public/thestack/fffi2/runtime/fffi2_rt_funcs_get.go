package runtime

import (
	"iter"
)

const slicePreallocMax = 4096

func getSliceRetr[D UnmarshallReaderI, T any](u D, read func(D) T) (r []T) {
	l, isNil := u.ReadSliceLength()
	if isNil || u.Err() != nil {
		return nil
	}
	r = make([]T, 0, min(l, slicePreallocMax))
	for range l {
		v := read(u)
		if u.Err() != nil {
			return r
		}
		r = append(r, v)
	}
	return r
}

func iterateSliceRetr[D UnmarshallReaderI, T any](u D, read func(D) T) iter.Seq[T] {
	return func(yield func(T) bool) {
		l, isNil := u.ReadSliceLength()
		if isNil || u.Err() != nil {
			return
		}
		var i int
		for i = 0; i < l; i++ {
			v := read(u)
			if u.Err() != nil {
				return
			}
			if !yield(v) {
				i++ // element i was already read before yield aborted
				break
			}
		}
		for ; i < l; i++ {
			_ = read(u)
			if u.Err() != nil {
				return
			}
		}
	}
}

func GetBoolRetr[D UnmarshallReaderI, T ~bool](unmarshaller D) (r T) {
	return T(unmarshaller.ReadBool())
}

func GetRuneRetr[D UnmarshallReaderI, T ~rune](unmarshaller D) (r T) {
	return T(unmarshaller.ReadInt32())
}

func GetUint8Retr[D UnmarshallReaderI, T ~uint8](unmarshaller D) (r T) {
	return T(unmarshaller.ReadUint8())
}

func GetUint16Retr[D UnmarshallReaderI, T ~uint16](unmarshaller D) (r T) {
	return T(unmarshaller.ReadUint16())
}

func GetUint32Retr[D UnmarshallReaderI, T ~uint32](unmarshaller D) (r T) {
	return T(unmarshaller.ReadUint32())
}

func GetUint64Retr[D UnmarshallReaderI, T ~uint64](unmarshaller D) (r T) {
	return T(unmarshaller.ReadUint64())
}

func GetStringRetr[D UnmarshallReaderI, T ~string](unmarshaller D) (r T) {
	return T(unmarshaller.ReadString())
}

func GetStringRetrMostLikelyEmpty[D UnmarshallReaderI, T ~string](unmarshaller D) (r T) {
	return T(unmarshaller.ReadStringMostLikelyEmpty())
}

func GetInt8Retr[D UnmarshallReaderI, T ~int8](unmarshaller D) (r T) {
	return T(unmarshaller.ReadInt8())
}

func GetInt16Retr[D UnmarshallReaderI, T ~int16](unmarshaller D) (r T) {
	return T(unmarshaller.ReadInt16())
}

func GetInt32Retr[D UnmarshallReaderI, T ~int32](unmarshaller D) (r T) {
	return T(unmarshaller.ReadInt32())
}

func GetInt64Retr[D UnmarshallReaderI, T ~int64](unmarshaller D) (r T) {
	return T(unmarshaller.ReadInt64())
}

func GetFloat32Retr[D UnmarshallReaderI, T ~float32](unmarshaller D) (r T) {
	return T(unmarshaller.ReadFloat32())
}

func GetFloat32Array2Retr[D UnmarshallReaderI, T ~float32](unmarshaller D) (r [2]T) {
	r[0] = T(unmarshaller.ReadFloat32())
	r[1] = T(unmarshaller.ReadFloat32())
	return
}

func GetFloat32Array3Retr[D UnmarshallReaderI, T ~float32](unmarshaller D) (r [3]T) {
	r[0] = T(unmarshaller.ReadFloat32())
	r[1] = T(unmarshaller.ReadFloat32())
	r[2] = T(unmarshaller.ReadFloat32())
	return
}

func GetFloat32Array4Retr[D UnmarshallReaderI, T ~float32](unmarshaller D) (r [4]T) {
	r[0] = T(unmarshaller.ReadFloat32())
	r[1] = T(unmarshaller.ReadFloat32())
	r[2] = T(unmarshaller.ReadFloat32())
	r[3] = T(unmarshaller.ReadFloat32())
	return
}

func GetFloat64Retr[D UnmarshallReaderI, T ~float64](unmarshaller D) (r T) {
	return T(unmarshaller.ReadFloat64())
}

func GetFloat64Array4Retr[D UnmarshallReaderI, T ~float64](unmarshaller D) (r [4]T) {
	r[0] = T(unmarshaller.ReadFloat64())
	r[1] = T(unmarshaller.ReadFloat64())
	r[2] = T(unmarshaller.ReadFloat64())
	r[3] = T(unmarshaller.ReadFloat64())
	return
}

func GetComplex64Retr[D UnmarshallReaderI, T ~complex64](unmarshaller D) (r T) {
	return T(unmarshaller.ReadComplex64())
}

func GetComplex64Array2Retr[D UnmarshallReaderI, T ~complex64](unmarshaller D) (r [2]T) {
	r[0] = T(unmarshaller.ReadComplex64())
	r[1] = T(unmarshaller.ReadComplex64())
	return
}

func GetComplex128Retr[D UnmarshallReaderI, T ~complex128](unmarshaller D) (r T) {
	return T(unmarshaller.ReadComplex128())
}

func GetUintptrRetr[D UnmarshallReaderI, T ~uintptr](unmarshaller D) (r T) {
	return T(unmarshaller.ReadUintptr())
}

func GetBytesRetr[D UnmarshallReaderI](unmarshaller D) (r []byte) {
	return unmarshaller.ReadBytes()
}

func GetBoolSliceRetr[D UnmarshallReaderI, T ~bool](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadBool()) })
}

func GetRuneSliceRetr[D UnmarshallReaderI, T ~rune](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt32()) })
}

func GetFloat32SliceRetr[D UnmarshallReaderI, T ~float32](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadFloat32()) })
}

func GetFloat64SliceRetr[D UnmarshallReaderI, T ~float64](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadFloat64()) })
}

func GetComplex64SliceRetr[D UnmarshallReaderI, T ~complex64](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadComplex64()) })
}

func GetComplex128SliceRetr[D UnmarshallReaderI, T ~complex128](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadComplex128()) })
}

func GetUint8SliceRetr[D UnmarshallReaderI, T ~uint8](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint8()) })
}

func GetUint16SliceRetr[D UnmarshallReaderI, T ~uint16](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint16()) })
}

func GetUint32SliceRetr[D UnmarshallReaderI, T ~uint32](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint32()) })
}

func GetUint64SliceRetr[D UnmarshallReaderI, T ~uint64](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint64()) })
}

func GetUintptrSliceRetr[D UnmarshallReaderI, T ~uintptr](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUintptr()) })
}

func GetInt8SliceRetr[D UnmarshallReaderI, T ~int8](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt8()) })
}

func GetInt16SliceRetr[D UnmarshallReaderI, T ~int16](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt16()) })
}

func GetInt32SliceRetr[D UnmarshallReaderI, T ~int32](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt32()) })
}

func GetInt64SliceRetr[D UnmarshallReaderI, T ~int64](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt64()) })
}

func GetStringSliceRetr[D UnmarshallReaderI, T ~string](unmarshaller D) []T {
	return getSliceRetr(unmarshaller, func(u D) T { return T(u.ReadString()) })
}

func IterateBoolSliceRetr[D UnmarshallReaderI, T ~bool](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadBool()) })
}

func IterateRuneSliceRetr[D UnmarshallReaderI, T ~rune](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt32()) })
}

func IterateUint8SliceRetr[D UnmarshallReaderI, T ~uint8](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint8()) })
}

func IterateUint16SliceRetr[D UnmarshallReaderI, T ~uint16](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint16()) })
}

func IterateUint32SliceRetr[D UnmarshallReaderI, T ~uint32](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint32()) })
}

func IterateUint64SliceRetr[D UnmarshallReaderI, T ~uint64](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadUint64()) })
}

func IterateInt8SliceRetr[D UnmarshallReaderI, T ~int8](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt8()) })
}

func IterateInt16SliceRetr[D UnmarshallReaderI, T ~int16](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt16()) })
}

func IterateInt32SliceRetr[D UnmarshallReaderI, T ~int32](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt32()) })
}

func IterateInt64SliceRetr[D UnmarshallReaderI, T ~int64](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadInt64()) })
}

func IterateFloat32SliceRetr[D UnmarshallReaderI, T ~float32](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadFloat32()) })
}

func IterateFloat64SliceRetr[D UnmarshallReaderI, T ~float64](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadFloat64()) })
}

func IterateStringSliceRetr[D UnmarshallReaderI, T ~string](unmarshaller D) iter.Seq[T] {
	return iterateSliceRetr(unmarshaller, func(u D) T { return T(u.ReadString()) })
}
