package ir

import (
	"runtime"
)

type StackCapture struct {
	Files []string
	Lines []int
	Funcs []string
}

func NewStackCapture(skip int, depth int) (inst *StackCapture) {
	inst = &StackCapture{
		Files: nil,
		Lines: nil,
		Funcs: nil,
	}
	if depth > 0 {
		inst.capture(skip+2, depth)
	}
	return
}

func (inst *StackCapture) capture(skip int, depth int) {
	pcs := make([]uintptr, 2*depth)
	l := runtime.Callers(skip, pcs)
	if l == 0 {
		return
	}
	frames := runtime.CallersFrames(pcs[:l])
	files := make([]string, 0, l)
	lines := make([]int, 0, l)
	funcs := make([]string, 0, l)
	t := 0
	for {
		frame, more := frames.Next()
		files = append(files, frame.File)
		lines = append(lines, frame.Line)
		funcs = append(funcs, frame.Function)
		switch frame.Function {
		case "fmt.Fprintf", "fmt.Fprint":
			t = len(files)
		}
		if !more {
			break
		}
	}
	s := min(len(files), t+depth)
	inst.Files = files[t:s]
	inst.Lines = lines[t:s]
	inst.Funcs = funcs[t:s]
}

type DefaultCodeS struct {
}

var DefaultCode = &DefaultCodeS{}

func (inst *DefaultCodeS) UseDefaultCode() bool {
	return true
}

func (inst *DefaultCodeS) GetVerbatimCode() string {
	return ""
}

var _ VerbatimCodeI = (*DefaultCodeS)(nil)

type EmptyCodeS struct {
}

var EmptyCode = &EmptyCodeS{}

func (inst *EmptyCodeS) UseDefaultCode() bool {
	return false
}

func (inst *EmptyCodeS) GetVerbatimCode() string {
	return ""
}

var _ VerbatimCodeI = (*EmptyCodeS)(nil)
