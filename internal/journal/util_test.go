package journal

import "errors"

func errorsIsImpl(err, target error) bool { return errors.Is(err, target) }
