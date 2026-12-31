package eh

import (
	"fmt"
	"runtime"
)

type singleWrappedWithStackError struct {
	wrappedErr unwrapableSingleI
	stack      *stack
	cborData   []byte
}

func (inst *singleWrappedWithStackError) GetCBORStructuredData() []byte {
	return inst.cborData
}

func (inst *singleWrappedWithStackError) Error() string {
	return inst.wrappedErr.Error()
}

func (inst *singleWrappedWithStackError) StackTrace() StackTrace {
	return resolveStack(inst.stack)
}

func (inst *singleWrappedWithStackError) Unwrap() error {
	return inst.wrappedErr.Unwrap()
}

var _ unwrapableSingleI = (*singleWrappedWithStackError)(nil)
var _ stackTracerI = (*singleWrappedWithStackError)(nil)
var _ ErrorWithStructuredDataI = (*singleWrappedWithStackError)(nil)

type multiWrappedWithStackError struct {
	wrappedErr unwrapableMultiI
	stack      *stack
	cborData   []byte
}

func (inst *multiWrappedWithStackError) GetCBORStructuredData() []byte {
	return inst.cborData
}

func (inst *multiWrappedWithStackError) Error() string {
	return inst.wrappedErr.Error()
}

func (inst *multiWrappedWithStackError) StackTrace() StackTrace {
	return resolveStack(inst.stack)
}

func (inst *multiWrappedWithStackError) Unwrap() []error {
	return inst.wrappedErr.Unwrap()
}

var _ unwrapableMultiI = (*multiWrappedWithStackError)(nil)
var _ stackTracerI = (*multiWrappedWithStackError)(nil)
var _ ErrorWithStructuredDataI = (*multiWrappedWithStackError)(nil)

type withStackError struct {
	err      error
	stack    *stack
	cborData []byte
}

func (inst *withStackError) GetCBORStructuredData() []byte {
	return inst.cborData
}

func (inst *withStackError) Error() string {
	return inst.err.Error()
}

func (inst *withStackError) StackTrace() StackTrace {
	return resolveStack(inst.stack)
}

var _ error = (*withStackError)(nil)
var _ stackTracerI = (*withStackError)(nil)
var _ ErrorWithStructuredDataI = (*withStackError)(nil)

func wrapWithStack(err error, s *stack, cborData []byte) error {
	switch e := err.(type) {
	case unwrapableMultiI:
		return &multiWrappedWithStackError{
			wrappedErr: e,
			stack:      s,
			cborData:   cborData,
		}
	case unwrapableSingleI:
		return &singleWrappedWithStackError{
			wrappedErr: e,
			stack:      s,
			cborData:   cborData,
		}
	}
	return &withStackError{
		err:      err,
		stack:    s,
		cborData: cborData,
	}
}

func errorfWithData(skip int, cborData []byte, format string, a ...any) error {
	err := fmt.Errorf(format, a...)
	return wrapWithStack(err, callers(skip), cborData)
}

func ErrorfWithData(cborData []byte, format string, a ...any) error {
	return errorfWithData(4, cborData, format, a...)
}

// ErrorfWithDataSkip constructs an error with CBOR structured data and a stack
// trace skipping extraSkip additional caller frames above the immediate caller
// (used by wrapper builders such as eb.ErrorBuilder.Errorf).
func ErrorfWithDataSkip(extraSkip int, cborData []byte, format string, a ...any) error {
	if extraSkip < 0 {
		extraSkip = 0
	}
	return errorfWithData(4+extraSkip, cborData, format, a...)
}

func ErrorfWithDataWithoutStack(cborData []byte, format string, a ...any) error {
	err := fmt.Errorf(format, a...)
	return wrapWithStack(err, nil, cborData)
}

func Errorf(format string, a ...any) error {
	return errorfWithData(4, nil, format, a...)
}

func New(msg string) error {
	return errorfWithData(4, nil, "%s", msg)
}

const maxStackDepth = 32

func callers(skip int) *stack {
	var pc [maxStackDepth]uintptr
	n := runtime.Callers(skip, pc[:])
	r := pc[0:n]
	return (*stack)(&r)
}
