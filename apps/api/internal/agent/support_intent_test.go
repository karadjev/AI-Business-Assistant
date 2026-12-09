package agent

import "testing"

func TestExplicitStaffRequest(t *testing.T) {
	for text, want := range map[string]bool{
		"Передайте диалог сотруднику.":                     true,
		"Хочу поговорить с человеком.":                     true,
		"Салам! Соедините меня с оператором.":              true,
		"Не переводите меня к оператору.":                  false,
		"Не хочу поговорить с человеком.":                  false,
		"Не надо, соедините меня с сотрудником позже.":     false,
		"Соедините с оператором. Нет, не надо.":            false,
		"Если нужен человек, соедините меня с оператором.": false,
		"Сколько сотрудников работает?":                    false,
		"Он написал: «подключите сотрудника».":             false,
	} {
		if got := ExplicitStaffRequest(text); got != want {
			t.Errorf("%q: handoff=%v, want %v", text, got, want)
		}
	}
}

func TestScheduleFAQRestrictsScope(t *testing.T) {
	faq := "Какой график работы офиса?"
	answers := map[string]string{faq: "Открыто с 09:00 до 17:00."}
	for query, want := range map[string]string{
		"По каким дням вы работаете?":              faq,
		"По каким дням вы принимаете посетителей?": faq,
		"Когда открывается офис в пятницу?":        "",
		"Когда открывается офис на улице Ленина?":  "",
		"Мне не нужен график работы":               "",
	} {
		if got := genericScheduleFAQ(query, []string{faq}, answers); got != want {
			t.Errorf("%q: FAQ=%q, want %q", query, got, want)
		}
	}
	if !contradictsSupportTopic("Кӏант. А во сколько закрывается?", "Где находится офис?") ||
		contradictsSupportTopic("А во сколько закрывается?", faq) {
		t.Fatal("address must not satisfy a question about hours")
	}
}
