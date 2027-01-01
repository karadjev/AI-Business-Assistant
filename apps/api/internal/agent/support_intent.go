package agent

import (
	"regexp"
	"strings"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/ingush"
)

var (
	supportClauses   = regexp.MustCompile(`[.!?;\n]+|[,—:]\s*`)
	requestStaff     = regexp.MustCompile(`(?:^| )(?:соедините|свяжите|переключите|передайте|позовите|пригласите|подключите)(?: диалог| меня| пожалуйста)? (?:с |к )?(?:живым )?(?:сотрудник(?:у|ом|а)?|оператор(?:у|ом|а)?|человек(?:у|ом|а)?)(?: |$)|(?:^| )(?:(?:мне (?:нужен|нужна))|(?:хочу|можно) (?:поговорить|связаться|пообщаться|обсудить(?: это)?) с) (?:живым )?(?:сотрудник(?:ом)?|оператор(?:ом)?|человек(?:ом)?)(?: |$)`)
	staffNegation    = regexp.MustCompile(`(?:^| )(?:не|нет|без|никогда|отменяю|вместо|если|цитата)(?: |$)`)
	cancelHandoff    = regexp.MustCompile(`(?:^| )(?:не надо|не нужно|не сейчас|не переводите|не соединяйте|не передавайте|отменяю)(?: |$)`)
	scheduleQuestion = regexp.MustCompile(`^(?:подскажите )?(?:по каким дням (?:вы )?(?:работаете|принимаете (?:клиентов|посетителей))|(?:когда|во сколько) (?:(?:у вас|ваш|ваша) )?(?:(?:офис|магазин|пункт|компания) )?(?:открыт[ао]?|открывается|закрывается|работает)(?: (?:офис|магазин|пункт|компания))?|(?:когда|во сколько) вы (?:открываетесь|закрываетесь|работаете)|(?:какой )?(?:режим|график) работы(?: (?:офиса|магазина|пункта))?)$`)
	scheduleFAQ      = regexp.MustCompile(`^(?:когда работает (?:тестовый )?(?:офис|магазин|пункт)|(?:какой )?(?:режим|график) работы(?: (?:офиса|магазина|пункта))?)$`)
	addressTopic     = regexp.MustCompile(`(?:^| )(?:адрес|находитесь|находится|добраться)(?: |$)`)
	timeTopic        = regexp.MustCompile(`(?:^| )(?:во сколько|по каким дням|график|режим|закрывается|открывается)(?: |$)`)
	hoursEvidence    = regexp.MustCompile(`[0-9]{1,2}:[0-9]{2}`)
)

// ExplicitStaffRequest matches an affirmative request in the latest turn. It
// does not infer a handoff from a mention, a quotation or an earlier turn.
func ExplicitStaffRequest(text string) bool {
	if quotedSupportText(text) {
		return false
	}
	if cancelHandoff.MatchString(supportText(text)) {
		return false
	}
	for i, clause := range supportClauses.Split(strings.ToLower(text), -1) {
		clause = strings.Join(strings.Fields(clause), " ")
		// In "не надо, соедините..." the first clause may negate the second.
		if i == 0 && staffNegation.MatchString(clause) {
			return false
		}
		if requestStaff.MatchString(clause) && !staffNegation.MatchString(clause) {
			return true
		}
	}
	return false
}

func quotedSupportText(text string) bool {
	return strings.ContainsAny(text, "`«»„“”\"")
}

func supportText(text string) string {
	return strings.Join(strings.FieldsFunc(ingush.NormalizeToken(text), func(r rune) bool {
		return strings.ContainsRune(" ,.!?;:—–\t\n\r", r)
	}), " ")
}

// genericScheduleFAQ is a bounded server interpretation for an unqualified
// business-hours question. Specific dates, branches and other qualifiers go
// through the model with the original wording and its dialogue context.
func genericScheduleFAQ(text string, questions []string, answers map[string]string) string {
	if !scheduleQuestion.MatchString(supportText(text)) {
		return ""
	}
	var match string
	for _, question := range questions {
		if scheduleFAQ.MatchString(supportText(question)) && hoursEvidence.MatchString(answers[question]) {
			if match != "" {
				return ""
			}
			match = question
		}
	}
	return match
}

func contradictsSupportTopic(text, question string) bool {
	text, question = supportText(text), supportText(question)
	return timeTopic.MatchString(text) && addressTopic.MatchString(question) ||
		addressTopic.MatchString(text) && scheduleFAQ.MatchString(question)
}

// ScopedFAQRelevant permits reviewed static information in the closed chat.
// Price, stock and order state need a current catalog or order operation.
func ScopedFAQRelevant(text, question, answer string) bool {
	text, question = supportText(text), supportText(question)
	if blockedFAQRequest.MatchString(text) || blockedFAQRequest.MatchString(question) || qualifiedFAQRequest.MatchString(text) ||
		blockedFAQAnswer.MatchString(supportText(answer)) || contradictsSupportTopic(text, question) {
		return false
	}
	switch {
	case (pickupAddress.MatchString(text) || pickupFollowup.MatchString(text)) && pickupQuestion.MatchString(question):
		return pickupQuestion.MatchString(supportText(answer)) && !timeTopic.MatchString(text)
	case scheduleQuestion.MatchString(text) && scheduleFAQ.MatchString(question):
		return hoursEvidence.MatchString(answer)
	}
	return false
}

var (
	pickupAddress       = regexp.MustCompile(`(?:адрес.*(?:забра|забир|самовывоз)|куда подъехать.*(?:заказ|забра)|где .*самовывоз|где забрать заказ|где забирать заказ|(?:адрес|где) .*пункт.*выдач)`)
	pickupFollowup      = regexp.MustCompile(`^(?:дика денабилла )?пункт (?:самовывоза|выдачи) где (?:он|это)$`)
	pickupQuestion      = regexp.MustCompile(`(?:пункт (?:самовывоза|выдачи)|самовывоз|забрать заказ)`)
	qualifiedFAQRequest = regexp.MustCompile(`[0-9]|(?:другой|другом|филиал|вместо|не нужен|не нужно|не спрашиваю)`)
	blockedFAQRequest   = regexp.MustCompile(`(?:цен[ауы]|стоимост|сколько стоит|рубл|наличи|остаток|скидк|оплат|зарезерв|заброниру|оформи|отмени|отправь|доставь|подтверди|инструкци)`)
	blockedFAQAnswer    = regexp.MustCompile(`(?:₽|\brub\b|рубл|скидк|оплач|одобрен|зарезерв|забронир|оформлен|отменён|отменен|отправлен|подтвержд|остаток|в наличии)`)
)
