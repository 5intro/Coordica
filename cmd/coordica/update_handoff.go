package main

import (
	"coordica/internal/app"
	"coordica/internal/selfupdate"
	"errors"
)

// Called only while the original admission gate is fenced and all admitted
// work has drained. Positive absence must precede a new witness and precede
// withdrawal. Every uncertain outcome propagates the fail-closed gate error.
func commitCenterUpdateHandoff(absent func() error, prepare func() (func() error, error), request func() error) error {
	if e := absent(); e != nil {
		return e
	}
	var withdraw func() error
	if prepare != nil {
		var e error
		withdraw, e = prepare()
		if e != nil {
			if errors.Is(e, app.ErrUpdateWitnessUnresolved) {
				return errors.Join(selfupdate.ErrHandoffUnresolved, e)
			}
			return e
		}
	}
	e := request()
	if e != nil && !errors.Is(e, selfupdate.ErrHandoffUnresolved) && withdraw != nil {
		if absenceErr := absent(); absenceErr != nil {
			return absenceErr
		}
		if withdrawalErr := withdraw(); withdrawalErr != nil {
			return errors.Join(selfupdate.ErrHandoffUnresolved, withdrawalErr)
		}
	}
	return e
}
