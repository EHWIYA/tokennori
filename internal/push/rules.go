package push

import (
	"fmt"
	"math"
)

// Limit은 알림 판단에 쓰는 한도 값이다(화면 data.json의 한도와 같은 값).
type Limit struct {
	Key       string // 출처·계정·한도·기간을 합친 고유 이름
	Account   string // 화면 계정 이름
	Kind      string // "주간", "5시간" 등
	Minutes   int64
	Used      float64
	Projected *float64
	Pace      string // ok, fast, danger, reset
	Resets    int64
	Observed  int64
	// Expiring은 곧 초기화되는데 많이 남을 한도, Leftover는 그때 남을 %다.
	Expiring bool
	Leftover *float64
}

// Sent는 그 한도에 마지막으로 보낸 알림이다.
type Sent struct {
	Resets int64
	Level  int
}

const (
	// 기간이 하루 이상이면 '주간'처럼 길게 보고 속도로 판단한다.
	longWindow = 1440
	// 짧은 한도(5시간)는 이 %를 넘으면 알린다.
	shortThreshold = 90
	// 받은 지 이보다 오래된 값으로는 알리지 않는다.
	staleSeconds = 1800
	// 초기화 시각이 이만큼 안에서 흔들리면 같은 기간으로 본다(Codex 값은 몇 초씩 바뀐다).
	sameWindow = 600
)

// Level은 지금 알릴 단계다: 0 없음, 1 빠름, 2 위험.
// 사용자 기준(④): 주간처럼 긴 한도는 상태(빠름·위험), 5시간처럼 짧은 한도는 90% 이상만.
func Level(l Limit, now int64) int {
	if l.Resets <= now || now-l.Observed > staleSeconds {
		return 0
	}
	if l.Minutes >= longWindow {
		switch l.Pace {
		case "danger":
			return 2
		case "fast":
			return 1
		}
		return 0
	}
	if l.Used >= shortThreshold {
		return 2
	}
	return 0
}

// DangerUntil은 위험 한도가 배지에 포함될 마지막 초 바로 다음 시각이다.
func DangerUntil(l Limit, now int64) int64 {
	if l.Observed > now || Level(l, now) != 2 {
		return 0
	}
	return min(l.Resets, l.Observed+staleSeconds+1)
}

// Decide는 보낼지와 단계를 정한다. 한 기간에 단계마다 한 번만, 더 높아질 때만 보낸다.
func Decide(l Limit, prev *Sent, now int64) (bool, int) {
	lv := Level(l, now)
	if lv == 0 {
		return false, 0
	}
	if prev != nil && math.Abs(float64(prev.Resets-l.Resets)) <= sameWindow && prev.Level >= lv {
		return false, 0
	}
	return true, lv
}

// DecideExpire는 '곧 사라짐' 알림을 보낼지 정한다. 기간마다 한 번이다.
func DecideExpire(l Limit, prev *Sent, now int64) bool {
	if !l.Expiring || l.Resets <= now || now-l.Observed > staleSeconds {
		return false
	}
	return prev == nil || math.Abs(float64(prev.Resets-l.Resets)) > sameWindow
}

// ExpireText는 '곧 사라짐' 알림 글이다.
func ExpireText(l Limit, now int64) Message {
	body := "초기화까지 " + left(l.Resets-now)
	if l.Leftover != nil {
		body = fmt.Sprintf("이 속도면 약 %.0f%% 남은 채 초기화 · ", *l.Leftover) + body
	}
	return Message{Title: fmt.Sprintf("%s %s 한도 곧 사라짐", l.Account, l.Kind), Body: body + " · 지금 몰아 쓰기 좋아요", Tag: l.Key + "|expire"}
}

func left(seconds int64) string {
	m := seconds / 60
	if m < 0 {
		m = 0
	}
	join := func(a int64, ua string, b int64, ub string) string {
		if b == 0 {
			return fmt.Sprintf("%d%s", a, ua)
		}
		return fmt.Sprintf("%d%s %d%s", a, ua, b, ub)
	}
	if m >= 1440 {
		return join(m/1440, "일", m%1440/60, "시간")
	}
	if m >= 60 {
		return join(m/60, "시간", m%60, "분")
	}
	return fmt.Sprintf("%d분", m)
}

// Text는 알림 제목과 본문을 만든다.
func Text(l Limit, level int, now int64) Message {
	until := "초기화까지 " + left(l.Resets-now)
	if l.Minutes < longWindow {
		return Message{Title: fmt.Sprintf("%s %s 한도 %.0f%%", l.Account, l.Kind, l.Used), Body: until + " · 다른 계정으로 옮길 때예요", Tag: l.Key}
	}
	state := "빠름"
	if level >= 2 {
		state = "위험"
	}
	body := fmt.Sprintf("지금 %.0f%%", l.Used)
	if l.Projected != nil {
		body += fmt.Sprintf(" · 이 속도면 초기화 때 %.0f%%", *l.Projected)
	}
	return Message{Title: fmt.Sprintf("%s %s 한도 %s", l.Account, l.Kind, state), Body: body + " · " + until, Tag: l.Key}
}
