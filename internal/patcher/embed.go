package patcher

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed data/patch.json
var embeddedPatchJSON []byte

// LoadEmbeddedBag decodes the built-in merged patch rules.
func LoadEmbeddedBag() (*Bag, error) {
	var bag Bag
	if err := json.Unmarshal(embeddedPatchJSON, &bag); err != nil {
		return nil, fmt.Errorf("解析内置补丁规则失败: %w", err)
	}
	return &bag, nil
}
