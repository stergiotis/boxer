package env

import (
	"strconv"
	"time"
)

// Effective returns the value v resolves to, as text, and the tier it comes
// from. It is for a listing that shows what the process uses, which Lookup
// cannot say: Lookup reads the environment alone, so a value a flag, an
// Override or a NAME_FILE supplied reads as unset there, and a value that does
// not parse reads as set although the default applies.
//
// Looking does not resolve: a variable nobody read yet stays unread, so a
// value that reaches the environment before the first Get is still seen. A
// flag's value the environment gives as well is reported as the
// environment's, since a derived flag takes it from there when the command
// line has none. A Sensitive variable's value comes back as it is; the caller
// withholds it.
//
// A VarI that is none of this package's types resolves from Lookup and its
// default.
func Effective(v VarI) (value string, src ValueSourceE) {
	if e, ok := v.(interface{ effective() (string, ValueSourceE) }); ok {
		return e.effective()
	}
	if raw, set := v.Lookup(); set {
		return raw, ValueSourceEnv
	}
	return v.Spec().Default, ValueSourceDefault
}

// peek is get without keeping what it read.
func (inst *resolved[T]) peek(fromEnv func() (value T, src ValueSourceE)) (out T, src ValueSourceE) {
	inst.mu.Lock()
	overridden, override := inst.overridden, inst.override
	cached, value, source := inst.cached, inst.value, inst.source
	inst.mu.Unlock()
	switch {
	case overridden:
		return override, ValueSourceOverride
	case cached && source != ValueSourceFlag:
		return value, source
	}
	out, src = fromEnv()
	if cached && (src != ValueSourceEnv || out != value) {
		return value, source
	}
	return
}

func (inst *StringVar) effective() (value string, src ValueSourceE) {
	return inst.res.peek(inst.resolveEnv)
}

func (inst *PathVar) effective() (value string, src ValueSourceE) {
	return inst.res.peek(inst.resolveEnv)
}

func (inst *CategorialStringVar) effective() (value string, src ValueSourceE) {
	return inst.res.peek(inst.resolveEnv)
}

func (inst *BoolVar) effective() (value string, src ValueSourceE) {
	b, src := inst.res.peek(inst.resolveEnv)
	return strconv.FormatBool(b), src
}

func (inst *IntVar) effective() (value string, src ValueSourceE) {
	i, src := inst.res.peek(inst.resolveEnv)
	return strconv.FormatInt(i, 10), src
}

func (inst *FloatVar) effective() (value string, src ValueSourceE) {
	f, src := inst.res.peek(inst.resolveEnv)
	return strconv.FormatFloat(f, 'g', -1, 64), src
}

func (inst *DurationVar) effective() (value string, src ValueSourceE) {
	var d time.Duration
	d, src = inst.res.peek(inst.resolveEnv)
	return d.String(), src
}
