package errors

// FieldConflicts 只包含本次提交中调用者可见且发生冲突的字段。
type FieldConflicts map[string]FieldConflict

type FieldConflict struct {
	Current any `json:"current"`
}

func (FieldConflicts) Error() string { return "field conflict" }
