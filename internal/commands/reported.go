package commands

// ReportedError is a failure of a command that has already printed its result.
// Its message goes to stderr only, so that stdout stays one JSON document.
type ReportedError struct{ message string }

func (e *ReportedError) Error() string { return e.message }
