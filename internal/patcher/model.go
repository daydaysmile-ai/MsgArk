package patcher

import (
	"encoding/json"
	"fmt"
)

// ByteArray serializes to/from a JSON array of unsigned integers (0-255),
// matching the patch.json format instead of Go's default base64 encoding.
type ByteArray []byte

func (b *ByteArray) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*b = nil
		return nil
	}
	var ints []int
	if err := json.Unmarshal(data, &ints); err != nil {
		return fmt.Errorf("解析字节数组失败: %w", err)
	}
	out := make([]byte, len(ints))
	for i, v := range ints {
		if v < 0 || v > 255 {
			return fmt.Errorf("字节值越界 [%d]=%d", i, v)
		}
		out[i] = byte(v)
	}
	*b = out
	return nil
}

func (b ByteArray) MarshalJSON() ([]byte, error) {
	if b == nil {
		return []byte("null"), nil
	}
	ints := make([]int, len(b))
	for i, v := range b {
		ints[i] = int(v)
	}
	return json.Marshal(ints)
}

type Bag struct {
	Apps          map[string]*AppConfig `json:"Apps"`
	LatestVersion string                `json:"LatestVersion"`
	Notice        string                `json:"Notice"`
	NoticeUrl     string                `json:"NoticeUrl"`
	PatchVersion  int64                 `json:"PatchVersion"`
}

func (b *Bag) Clone() *Bag {
	if b == nil {
		return nil
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return &Bag{Apps: map[string]*AppConfig{}}
	}
	var c Bag
	if err := json.Unmarshal(raw, &c); err != nil {
		return &Bag{Apps: map[string]*AppConfig{}}
	}
	return &c
}

type AppConfig struct {
	Name                  string                        `json:"Name"`
	FileTargetInfos       map[string]*TargetInfo        `json:"FileTargetInfos"`
	FileModifyInfos       map[string][]ModifyInfo       `json:"FileModifyInfos"`
	FileCommonModifyInfos map[string][]CommonModifyInfo `json:"FileCommonModifyInfos"`
}

type TargetInfo struct {
	Name                   string `json:"Name"`
	RelativePath           string `json:"RelativePath"`
	Memo                   string `json:"Memo"`
	StartVersion           string `json:"StartVersion"`
	EndVersion             string `json:"EndVersion"`
	RelativePathForVersion string `json:"RelativePathForVersion"`
}

type ModifyInfo struct {
	Name       string   `json:"Name"`
	Version    string   `json:"Version"`
	SHA1Before string   `json:"SHA1Before"`
	SHA1After  string   `json:"SHA1After"`
	Changes    []Change `json:"Changes"`
}

type CommonModifyInfo struct {
	Name            string           `json:"Name"`
	StartVersion    string           `json:"StartVersion"`
	EndVersion      string           `json:"EndVersion"`
	ReplacePatterns []ReplacePattern `json:"ReplacePatterns"`
}

func (c *CommonModifyInfo) Categories() []string {
	seen := make(map[string]struct{})
	var out []string
	for _, p := range c.ReplacePatterns {
		if p.Category == "" {
			continue
		}
		if _, ok := seen[p.Category]; !ok {
			seen[p.Category] = struct{}{}
			out = append(out, p.Category)
		}
	}
	return out
}

type ReplacePattern struct {
	Search                  ByteArray `json:"Search"`
	Replace                 ByteArray `json:"Replace"`
	Category                string    `json:"Category"`
	Tips                    string    `json:"Tips"`
	SimilarCategories       []string  `json:"SimilarCategories"`
	ChooseSimilarCategories string    `json:"ChooseSimilarCategoriesMsg"`
}

type Change struct {
	Position int64     `json:"Position"`
	Content  ByteArray `json:"Content"`
}

// AppSpec describes metadata for a supported application.
type AppSpec struct {
	Key         string
	DisplayName string
	ShortName   string
	VersionFile string
}

var SupportedApps = []AppSpec{
	{Key: "Weixin", DisplayName: "微信 4.x", ShortName: "Weixin", VersionFile: "Weixin.dll"},
	{Key: "Wechat", DisplayName: "微信 3.x", ShortName: "WeChat", VersionFile: "WeChatWin.dll"},
	{Key: "QQNT", DisplayName: "QQNT", ShortName: "QQNT", VersionFile: "wrapper.node"},
	{Key: "QQ", DisplayName: "QQ 旧版", ShortName: "QQ", VersionFile: "IM.dll"},
	{Key: "TIM", DisplayName: "TIM", ShortName: "TIM", VersionFile: "IM.dll"},
}

func AppSpecByKey(key string) (AppSpec, bool) {
	for _, s := range SupportedApps {
		if s.Key == key {
			return s, true
		}
	}
	return AppSpec{}, false
}
