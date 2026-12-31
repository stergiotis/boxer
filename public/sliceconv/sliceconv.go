// Package sliceconv copies a slice into a slice of another element type,
// converting each element.
package sliceconv

import (
	"slices"
)

type integerI interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

type floatI interface {
	~float32 | ~float64
}

type complexNumberI interface {
	~complex64 | ~complex128
}

func CopySliceInt[U integerI, V integerI](src []U, dest []V) (retr []V) {
	retr = slices.Grow(dest, len(src))
	for i := range src {
		retr = append(retr, V(src[i]))
	}
	return
}
func CopySliceFloat[U floatI, V floatI](src []U, dest []V) (retr []V) {
	retr = slices.Grow(dest, len(src))
	for i := range src {
		retr = append(retr, V(src[i]))
	}
	return
}
func CopySliceComplex[U complexNumberI, V complexNumberI](src []U, dest []V) (retr []V) {
	retr = slices.Grow(dest, len(src))
	for i := range src {
		retr = append(retr, V(src[i]))
	}
	return
}
func CopySliceString[U ~string, V ~string](src []U, dest []V) (retr []V) {
	retr = slices.Grow(dest, len(src))
	for i := range src {
		retr = append(retr, V(src[i]))
	}
	return
}
func CopySliceInterfaceCastable[U any, I any](src []U, dest []I) (retr []I) {
	retr = slices.Grow(dest, len(src))
	for i := range src {
		var u any = src[i]
		ut, ok := u.(I)
		if ok {
			retr = append(retr, ut)
		}
	}
	return
}
