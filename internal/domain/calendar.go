package domain

import (
	"fmt"
	"strings"
)

const (
	DefaultStarYear   = 1100
	DefaultStarMonth  = 1
	DefaultStarDay    = 1
	DefaultStarHour   = 18
	DefaultStarMinute = 30

	MonthsPerYear  = 12
	DaysPerMonth   = 30
	DaysPerYear    = 360
	MinutesPerDay  = 1440
	MinutesPerYear = DaysPerYear * MinutesPerDay // 518400
)

// StarTime represents a point in the canonical Star Calendar (12 months x 30 days, 24h clock).
type StarTime struct {
	Year   int `json:"year"`
	Month  int `json:"month"`
	Day    int `json:"day"`
	Hour   int `json:"hour"`
	Minute int `json:"minute"`
}

// CalendarConfig describes a canonical or regional kingdom calendar relative to Star Calendar.
type CalendarConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	EraLabel    string `json:"era_label"`
	YearOffset  int    `json:"year_offset"`
	IsCanonical bool   `json:"is_canonical"`
}

// RoomBaseline holds region, calendar, and default atmosphere metadata for a room.
type RoomBaseline struct {
	Location   string
	Weather    string
	Atmosphere string
	RegionID   string
	RegionName string
	Calendar   CalendarConfig
}

func DefaultStarTime() StarTime {
	return StarTime{
		Year:   DefaultStarYear,
		Month:  DefaultStarMonth,
		Day:    DefaultStarDay,
		Hour:   DefaultStarHour,
		Minute: DefaultStarMinute,
	}
}

func DefaultCalendars() map[string]CalendarConfig {
	return map[string]CalendarConfig{
		"star": {
			ID:          "star",
			Name:        "星歷",
			EraLabel:    "星歷",
			YearOffset:  0,
			IsCanonical: true,
		},
		"orion": {
			ID:          "orion",
			Name:        "奧瑞恩王國曆",
			EraLabel:    "奧瑞恩曆",
			YearOffset:  -1000,
			IsCanonical: false,
		},
	}
}

func DefaultRoomBaseline(roomID string) RoomBaseline {
	cals := DefaultCalendars()
	switch roomID {
	case "forest-1":
		return RoomBaseline{
			Location:   "迷霧精靈林",
			Weather:    "微風轉涼",
			Atmosphere: "霧氣瀰漫，魔力微粒浮動",
			RegionID:   "region-forest",
			RegionName: "迷霧精靈領",
			Calendar:   cals["star"],
		}
	case "tower-1":
		return RoomBaseline{
			Location:   "王都魔法塔",
			Weather:    "晴朗微風",
			Atmosphere: "高聳石塔、星圖輝映",
			RegionID:   "region-capital",
			RegionName: "奧瑞恩王都",
			Calendar:   cals["orion"],
		}
	default:
		return RoomBaseline{
			Location:   "港邊酒館",
			Weather:    "晴朗微風",
			Atmosphere: "溫暖熱鬧",
			RegionID:   "region-port",
			RegionName: "港邊王領",
			Calendar:   cals["orion"],
		}
	}
}

// ToTimestamp converts StarTime to canonical sortable minutes from Star Year 0, Month 1, Day 1 00:00.
func (st StarTime) ToTimestamp() int64 {
	totalDays := int64(st.Year)*DaysPerYear + int64(st.Month-1)*DaysPerMonth + int64(st.Day-1)
	return totalDays*MinutesPerDay + int64(st.Hour*60+st.Minute)
}

// StarTimeFromTimestamp reconstructs a normalized StarTime from canonical minutes.
func StarTimeFromTimestamp(ts int64) StarTime {
	mod := func(a, b int64) int64 {
		return ((a % b) + b) % b
	}
	minuteOfDay := mod(ts, MinutesPerDay)
	totalDays := (ts - minuteOfDay) / MinutesPerDay
	dayOfYear := mod(totalDays, DaysPerYear)
	year := (totalDays - dayOfYear) / DaysPerYear
	month := int(dayOfYear/DaysPerMonth) + 1
	day := int(dayOfYear%DaysPerMonth) + 1

	return StarTime{
		Year:   int(year),
		Month:  month,
		Day:    day,
		Hour:   int(minuteOfDay / 60),
		Minute: int(minuteOfDay % 60),
	}
}

// Normalize rolls over out-of-range months, days, hours, or minutes cleanly.
func (st StarTime) Normalize() StarTime {
	if st.Year == 0 && st.Month == 0 && st.Day == 0 {
		return DefaultStarTime()
	}
	if st.Month == 0 {
		st.Month = 1
	}
	if st.Day == 0 {
		st.Day = 1
	}
	return StarTimeFromTimestamp(st.ToTimestamp())
}

// Advance adds months, days, hours, and minutes to StarTime and normalizes rollover.
func (st StarTime) Advance(months, days, hours, minutes int) StarTime {
	norm := st.Normalize()
	next := StarTime{
		Year:   norm.Year,
		Month:  norm.Month + months,
		Day:    norm.Day + days,
		Hour:   norm.Hour + hours,
		Minute: norm.Minute + minutes,
	}
	return next.Normalize()
}

// AdvanceToNextMorning advances by +1 day and sets time to 06:00.
func (st StarTime) AdvanceToNextMorning() StarTime {
	norm := st.Normalize()
	next := StarTime{
		Year:   norm.Year,
		Month:  norm.Month,
		Day:    norm.Day + 1,
		Hour:   6,
		Minute: 0,
	}
	return next.Normalize()
}

// AdvanceToTimeOfDay advances to the next occurrence of targetHour:targetMinute.
func (st StarTime) AdvanceToTimeOfDay(targetHour, targetMinute int, forceNextDay bool) StarTime {
	norm := st.Normalize()
	dayOffset := 0
	if forceNextDay || norm.Hour*60+norm.Minute >= targetHour*60+targetMinute {
		dayOffset = 1
	}
	return StarTime{
		Year:   norm.Year,
		Month:  norm.Month,
		Day:    norm.Day + dayOffset,
		Hour:   targetHour,
		Minute: targetMinute,
	}.Normalize()
}

// Season returns the 4-season meteorological classification (3-5 春, 6-8 夏, 9-11 秋, 12-2 冬).
func (st StarTime) Season() string {
	norm := st.Normalize()
	switch {
	case norm.Month >= 3 && norm.Month <= 5:
		return "春"
	case norm.Month >= 6 && norm.Month <= 8:
		return "夏"
	case norm.Month >= 9 && norm.Month <= 11:
		return "秋"
	default:
		return "冬"
	}
}

// TimeOfDay returns 清晨 / 正午 / 黃昏 / 深夜 from the 24-hour clock.
func (st StarTime) TimeOfDay() string {
	norm := st.Normalize()
	switch {
	case norm.Hour >= 5 && norm.Hour <= 9:
		return "清晨"
	case norm.Hour >= 10 && norm.Hour <= 15:
		return "正午"
	case norm.Hour >= 16 && norm.Hour <= 19:
		return "黃昏"
	default:
		return "深夜"
	}
}

func TimeOfDayToHourMinute(tod string) (int, int) {
	switch tod {
	case "清晨":
		return 6, 0
	case "正午":
		return 12, 0
	case "黃昏":
		return 18, 30
	case "深夜":
		return 22, 0
	default:
		return 18, 30
	}
}

func DeriveAge(birthTimestamp, currentTimestamp int64) int {
	if currentTimestamp <= birthTimestamp {
		return 1
	}
	age := int((currentTimestamp - birthTimestamp) / MinutesPerYear)
	if age < 1 {
		return 1
	}
	return age
}

// FormatCanonicalYear formats a canonical calendar year without exposing negative signs (§8.2).
func FormatCanonicalYear(year int, eraLabel string) string {
	if strings.TrimSpace(eraLabel) == "" {
		eraLabel = "星歷"
	}
	if year > 0 {
		return fmt.Sprintf("%s %d 年", eraLabel, year)
	}
	if year == 0 {
		return fmt.Sprintf("%s元年", eraLabel)
	}
	return fmt.Sprintf("%s前 %d 年", eraLabel, -year)
}

// FormatLocalYear formats a kingdom/faction era year without exposing negative signs or offset (§8.2).
func FormatLocalYear(starYear, yearOffset int, eraLabel string) string {
	localYear := starYear + yearOffset
	if localYear > 0 {
		return fmt.Sprintf("%s %d 年", eraLabel, localYear)
	}
	base := strings.TrimSpace(eraLabel)
	base = strings.TrimSuffix(base, "曆")
	base = strings.TrimSuffix(base, "歷")
	if base == "" {
		base = eraLabel
	}
	if localYear == 0 {
		return fmt.Sprintf("%s建國元年", base)
	}
	return fmt.Sprintf("%s建國前 %d 年", base, -localYear)
}

func FormatStarTime(st StarTime, cal *CalendarConfig) string {
	return FormatStarTimeWithEra(st, "星歷", cal)
}

func FormatStarTimeWithEra(st StarTime, canonicalEraLabel string, cal *CalendarConfig) string {
	norm := st.Normalize()
	if strings.TrimSpace(canonicalEraLabel) == "" {
		canonicalEraLabel = "星歷"
	}
	base := fmt.Sprintf("%s %d 月 %d 日 %02d:%02d（%s）",
		FormatCanonicalYear(norm.Year, canonicalEraLabel), norm.Month, norm.Day, norm.Hour, norm.Minute, norm.Season())
	if cal != nil && cal.YearOffset != 0 && cal.EraLabel != "" {
		return fmt.Sprintf("%s · %s", base, FormatLocalYear(norm.Year, cal.YearOffset, cal.EraLabel))
	}
	return base
}

func FormatStarTimeShort(st StarTime) string {
	norm := st.Normalize()
	return fmt.Sprintf("%s %d 月 %d 日 %02d:%02d", FormatCanonicalYear(norm.Year, "星歷"), norm.Month, norm.Day, norm.Hour, norm.Minute)
}

func SyncSceneCalendar(scene *SceneSnapshot, st StarTime, cal CalendarConfig) {
	norm := st.Normalize()
	scene.StarTime = &norm
	scene.StarTimestamp = norm.ToTimestamp()
	scene.Season = norm.Season()
	scene.TimeOfDay = norm.TimeOfDay()
	if cal.ID != "" {
		scene.CalendarID = cal.ID
		scene.CalendarName = cal.EraLabel
		scene.CalendarYearOffset = cal.YearOffset
		scene.LocalYear = norm.Year + cal.YearOffset
	}
}
