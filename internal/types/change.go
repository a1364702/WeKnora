package types

import (
	"encoding/json"
	"errors"
)

// Change 记录编辑开始时的值和本次目标值。可选字段用 *Change 表示是否提交。
type Change[T comparable] struct {
	Old T `json:"old"`
	New T `json:"new"`
}

// UnmarshalJSON 要求两端都有值，允许空字符串、零和 false。
func (c *Change[T]) UnmarshalJSON(data []byte) error {
	var pair struct {
		Old *T `json:"old"`
		New *T `json:"new"`
	}
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	if pair.Old == nil || pair.New == nil {
		return errors.New("change requires both old and new values")
	}
	c.Old, c.New = *pair.Old, *pair.New
	return nil
}
