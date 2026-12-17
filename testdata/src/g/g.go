package testdata

import (
	"errors"
	"fmt"
	"log"
)

func SimpleErrCheck(err error) error {
	if err != nil {
		return err
	}

	return nil
}

func ErrCheckWithInit() error {
	if err := doStep(); err != nil {
		return err
	}

	return nil
}

func MultiReturnErrCheck(err error) (int, error) {
	if err != nil {
		return 0, err
	}

	return 42, nil
}

type customErr struct{}

func (*customErr) Error() string { return "custom" }

func CustomErrCheck(e *customErr) error {
	if e != nil {
		return e
	}

	return nil
}

func WrappedErrCheck(err error) error { // want "cognitive complexity 1 of func WrappedErrCheck is high \\(> 0\\)"
	if err != nil { // +1
		return fmt.Errorf("wrap: %w", err)
	}

	return nil
}

func LoggedErrCheck(err error) error { // want "cognitive complexity 1 of func LoggedErrCheck is high \\(> 0\\)"
	if err != nil { // +1
		log.Println(err)
		return err
	}

	return nil
}

func NonErrorTypeNilCheck(err *int) *int { // want "cognitive complexity 1 of func NonErrorTypeNilCheck is high \\(> 0\\)"
	if err != nil { // +1
		return err
	}

	return nil
}

func ComplexWithErrCheck(err error, n int) string { // want "cognitive complexity 2 of func ComplexWithErrCheck is high \\(> 0\\)"
	if err != nil { // +1 (does not return err)
		return "error"
	}

	if n > 10 { // +1
		return "big"
	}

	return "small"
}

func doStep() error {
	return errors.New("fail")
}
