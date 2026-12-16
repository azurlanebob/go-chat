package director

import (
	"fmt"
	"regexp"
	"strings"
)

type ExtractedDisclosure struct {
	Field        string // "name" or "identity"
	FactCategory string // "identity"
	FactContent  string
	CardValue    string
}

var (
	reSelfName1 = regexp.MustCompile(`(?:我叫|我的名字(?:叫|是)|叫我)\s*[「『"']?([\p{Han}A-Za-z0-9・]{1,20})[」』"']?`)
	reSelfAge   = regexp.MustCompile(`我今年\s*([0-9]+|[一二兩三四五六七八九十百]+)\s*歲`)
)

// ExtractSelfDisclosures extracts explicit self-introduced name or age facts from dialogue
// without consuming LLM tokens, avoiding ambiguous statements.
func ExtractSelfDisclosures(text string) []ExtractedDisclosure {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	var out []ExtractedDisclosure
	if m := reSelfName1.FindStringSubmatch(trimmed); len(m) == 2 {
		candidate := strings.TrimRight(strings.TrimSpace(m[1]), "吧啊呢嗎啦的好就")
		if isValidDisclosedName(candidate) {
			out = append(out, ExtractedDisclosure{
				Field:        "name",
				FactCategory: "identity",
				FactContent:  fmt.Sprintf("自報姓名為「%s」", candidate),
				CardValue:    candidate,
			})
		}
	}

	if m := reSelfAge.FindStringSubmatch(trimmed); len(m) == 2 {
		if age := parseFlexibleNumber(m[1]); age > 0 {
			out = append(out, ExtractedDisclosure{
				Field:        "age_claim",
				FactCategory: "identity",
				FactContent:  fmt.Sprintf("親口表示自己今年 %d 歲", age),
				CardValue:    fmt.Sprintf("%d 歲", age),
			})
		}
	}

	return out
}

func isValidDisclosedName(candidate string) bool {
	if candidate == "" || len([]rune(candidate)) > 16 {
		return false
	}
	for _, bad := range []string{"他", "她", "它", "你", "您", "大家", "老闆", "夥計", "朋友", "什麼", "誰"} {
		if strings.HasPrefix(candidate, bad) {
			return false
		}
	}
	return true
}
