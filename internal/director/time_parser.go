package director

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

type TimeIntentKind int

const (
	TimeIntentNone TimeIntentKind = iota
	TimeIntentExplicit
	TimeIntentNextMorning
	TimeIntentTimeOfDay
	TimeIntentFuzzy
)

type TimeIntent struct {
	Kind        TimeIntentKind
	Months      int
	Days        int
	Hours       int
	Minutes     int
	TargetTOD   string // e.g., 清晨, 正午, 黃昏, 深夜
	ForceNext   bool
	Description string
}

var (
	hypotheticalMarkers = []string{
		"如果", "假設", "要是", "假如", "萬一", "或許會", "打算", "計畫", "計劃", "準備在", "想在",
		"what if", "if it ", "if we ", "if i ",
	}

	fuzzyTimeMarkers = []string{
		"過了一段時間", "一段時間後", "一段時間之後", "好一陣子", "一陣子後", "一陣子之後",
		"不知過了多久", "過了許久", "許久之後", "一段時日後", "過了沒多久", "沒多久後",
		"過了一會兒", "一會兒後", "過了不久", "不久後", "不知不覺過了",
		"some time later", "a while later", "after a while",
	}

	reYearSpan       = regexp.MustCompile(`(?:經過了?|過了|轉眼|大約)?\s*([一二兩三四五六七八九十百0-9]+)\s*(?:個)?年(?:後|之後|了|過去)?`)
	reMonthSpan      = regexp.MustCompile(`(?:經過了?|過了|轉眼|大約)?\s*([一二兩三四五六七八九十百0-9]+)\s*個月(?:後|之後|了|過去)?`)
	reWeekSpan       = regexp.MustCompile(`(?:經過了?|過了|轉眼|大約)?\s*([一二兩三四五六七八九十百0-9]+)\s*(?:個)?(?:週|周|星期|禮拜)(?:後|之後|了|過去)?`)
	reDaySpan        = regexp.MustCompile(`(?:經過了?|過了|轉眼|大約)?\s*([一二兩三四五六七八九十百0-9]+)\s*(?:天|日)(?:後|之後|了|過去)?`)
	reHourSpan       = regexp.MustCompile(`(?:經過了?|過了|轉眼|大約)?\s*([一二兩三四五六七八九十百半0-9]+)\s*(?:個)?(?:小時|鐘頭)(?:後|之後|了|過去)?`)
	reEnYearSpan     = regexp.MustCompile(`(?i)(\d+)\s+years?\s+later`)
	reEnMonthSpan    = regexp.MustCompile(`(?i)(\d+)\s+months?\s+later`)
	reEnDaySpan      = regexp.MustCompile(`(?i)(\d+)\s+days?\s+later`)
	reEnHourSpan     = regexp.MustCompile(`(?i)(\d+)\s+hours?\s+later`)
	reNextDayWithTOD = regexp.MustCompile(`(?:隔天|翌日|第二天)(清晨|早上|一早|正午|中午|黃昏|傍晚|深夜|晚上|夜晚)`)
)

// ParseTimeIntent inspects player narrative text to detect explicit or fuzzy Star Calendar progressions.
func ParseTimeIntent(text string) TimeIntent {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return TimeIntent{Kind: TimeIntentNone}
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range hypotheticalMarkers {
		if strings.Contains(lower, marker) {
			return TimeIntent{Kind: TimeIntentNone}
		}
	}

	// 1. Next morning / next day expressions
	if m := reNextDayWithTOD.FindStringSubmatch(trimmed); len(m) == 2 {
		tod := normalizeTOD(m[1])
		if tod == "清晨" {
			return TimeIntent{
				Kind:        TimeIntentNextMorning,
				TargetTOD:   "清晨",
				ForceNext:   true,
				Description: "時間推進至隔天清晨",
			}
		}
		return TimeIntent{
			Kind:        TimeIntentTimeOfDay,
			TargetTOD:   tod,
			ForceNext:   true,
			Description: "時間推進至隔天" + tod,
		}
	}
	for _, phrase := range []string{"到了隔天", "睡到隔天", "醒來已是隔天", "隔天", "翌日", "next morning"} {
		if strings.Contains(lower, phrase) {
			return TimeIntent{
				Kind:        TimeIntentNextMorning,
				TargetTOD:   "清晨",
				ForceNext:   true,
				Description: "時間推進至隔天清晨",
			}
		}
	}

	// 2. Explicit numeric spans (years, months, weeks, days, hours)
	var months, days, hours, mins int
	if m := reYearSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n := parseFlexibleNumber(m[1]); n > 0 {
			months += n * 12
		}
	} else if m := reEnYearSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			months += n * 12
		}
	}
	if m := reMonthSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n := parseFlexibleNumber(m[1]); n > 0 {
			months += n
		}
	} else if m := reEnMonthSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			months += n
		}
	}
	if m := reWeekSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n := parseFlexibleNumber(m[1]); n > 0 {
			days += n * 7
		}
	}
	if m := reDaySpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n := parseFlexibleNumber(m[1]); n > 0 {
			days += n
		}
	} else if m := reEnDaySpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			days += n
		}
	}
	if m := reHourSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if m[1] == "半" {
			mins += 30
		} else if n := parseFlexibleNumber(m[1]); n > 0 {
			hours += n
		}
	} else if m := reEnHourSpan.FindStringSubmatch(trimmed); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			hours += n
		}
	}

	if months > 0 || days > 0 || hours > 0 || mins > 0 {
		return TimeIntent{
			Kind:        TimeIntentExplicit,
			Months:      months,
			Days:        days,
			Hours:       hours,
			Minutes:     mins,
			Description: formatAdvanceDesc(months, days, hours, mins),
		}
	}

	// 3. Explicit time-of-day shift within narrative ("到了黃昏", "入夜了", "轉眼到了正午")
	for _, pair := range []struct {
		phrase string
		tod    string
	}{
		{"到了清晨", "清晨"},
		{"天亮了", "清晨"},
		{"到了正午", "正午"},
		{"到了中午", "正午"},
		{"到了黃昏", "黃昏"},
		{"到了傍晚", "黃昏"},
		{"到了深夜", "深夜"},
		{"入夜了", "深夜"},
	} {
		if strings.Contains(trimmed, pair.phrase) {
			return TimeIntent{
				Kind:        TimeIntentTimeOfDay,
				TargetTOD:   pair.tod,
				Description: "時間推進至" + pair.tod,
			}
		}
	}

	// 4. Fuzzy time spans -> pause & request confirmation
	for _, marker := range fuzzyTimeMarkers {
		if strings.Contains(lower, marker) {
			return TimeIntent{
				Kind:        TimeIntentFuzzy,
				Description: "偵測到模糊時間描述（" + marker + "）",
			}
		}
	}

	return TimeIntent{Kind: TimeIntentNone}
}

// ApplyTimeIntent computes the next StarTime and whether a full-day/narrator shift occurred.
func ApplyTimeIntent(current domain.StarTime, intent TimeIntent) (domain.StarTime, bool) {
	norm := current.Normalize()
	switch intent.Kind {
	case TimeIntentNextMorning:
		return norm.AdvanceToNextMorning(), true
	case TimeIntentTimeOfDay:
		h, m := domain.TimeOfDayToHourMinute(intent.TargetTOD)
		next := norm.AdvanceToTimeOfDay(h, m, intent.ForceNext)
		return next, next.Day != norm.Day || next.Month != norm.Month || next.Year != norm.Year || next.Season() != norm.Season()
	case TimeIntentExplicit:
		next := norm.Advance(intent.Months, intent.Days, intent.Hours, intent.Minutes)
		majorShift := intent.Months > 0 || intent.Days > 0 || next.Season() != norm.Season() || next.Year != norm.Year
		return next, majorShift
	default:
		return norm, false
	}
}

func normalizeTOD(raw string) string {
	switch raw {
	case "清晨", "早上", "一早":
		return "清晨"
	case "正午", "中午":
		return "正午"
	case "黃昏", "傍晚":
		return "黃昏"
	case "深夜", "晚上", "夜晚":
		return "深夜"
	default:
		return "清晨"
	}
}

func formatAdvanceDesc(months, days, hours, mins int) string {
	var parts []string
	if months > 0 {
		if months%12 == 0 {
			parts = append(parts, fmt.Sprintf("%d 年", months/12))
		} else {
			parts = append(parts, fmt.Sprintf("%d 個月", months))
		}
	}
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d 天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d 小時", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%d 分鐘", mins))
	}
	if len(parts) == 0 {
		return "時間推進"
	}
	return "經過了 " + strings.Join(parts, " ")
}

func parseFlexibleNumber(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n
	}
	digits := map[rune]int{
		'零': 0, '一': 1, '二': 2, '兩': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	runes := []rune(raw)
	if len(runes) == 1 {
		if runes[0] == '十' {
			return 10
		}
		return digits[runes[0]]
	}
	total := 0
	current := 0
	for _, r := range runes {
		switch r {
		case '百':
			if current == 0 {
				current = 1
			}
			total += current * 100
			current = 0
		case '十':
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
		default:
			if d, ok := digits[r]; ok {
				current = d
			}
		}
	}
	return total + current
}
