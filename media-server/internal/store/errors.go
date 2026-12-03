package store

// Error 是带 HTTP 状态与用户可读文案的业务错误（与 Java MediaException 对齐）。
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

// NewError 构造业务错误。
func NewError(status int, msg string) error { return &Error{Status: status, Msg: msg} }
