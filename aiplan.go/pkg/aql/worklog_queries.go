package aql

import (
	"maps"
	"math"
	"slices"
	"time"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/aql/parser"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/antlr4-go/antlr/v4"
	"gorm.io/gorm"
)

// worklogFields — поля одной записи работ. Их условия пишутся по колонкам worklogs и
// работают только внутри обёртки issueExpr.
var worklogFields = []string{"worklogauthor", "worklogdate", "worklogcomment"}

// timeTrackingFields — поля, которые не находят задачи проектов с выключенным учётом времени.
var timeTrackingFields = append([]string{"timespent"}, worklogFields...)

// issueExpr — выражение как условие на задачу. Если в нём есть поля записи, оно проверяется
// целиком для каждой записи работ: условия через AND сходятся на одной и той же записи.
// Части верхнего AND без этих полей остаются снаружи, чтобы отбор по ним шёл по индексам.
func (v *Visitor) issueExpr(expr parser.IExprContext) *gorm.DB {
	if !v.hasField(expr, worklogFields, false) {
		return expr.Accept(v).(*gorm.DB)
	}

	cond, record := v.newQuery(), v.newQuery()
	for _, part := range andParts(expr) {
		if v.hasField(part, worklogFields, false) {
			record = record.Where(part.Accept(v))
		} else {
			cond = cond.Where(part.Accept(v))
		}
	}

	const sameIssue = "worklogs.workspace_id = issues.workspace_id AND worklogs.project_id = issues.project_id AND worklogs.issue_id = issues.id"
	rows := v.newQuery().Select("1")
	if v.needsWorklog(expr) {
		// Такой EXISTS база превращает в соединение, а не проверяет каждую видимую задачу.
		rows = rows.Table("worklogs").Where(sameIssue)
	} else {
		// У задачи без записей остаётся строка с NULL: на ней срабатывают IS EMPTY и ветки OR без полей записи.
		rows = rows.Table("(SELECT 1) AS one").Joins("LEFT JOIN worklogs ON " + sameIssue)
	}
	return cond.Where("EXISTS (?)", rows.Where(record))
}

// needsWorklog — выражение заведомо ложно для задачи без записей работ.
func (v *Visitor) needsWorklog(expr parser.IExprContext) bool {
	return slices.ContainsFunc(andParts(expr), func(part parser.IExprContext) bool {
		switch e := part.(type) {
		case *parser.OrExprContext:
			return v.needsWorklog(e.Expr(0)) && v.needsWorklog(e.Expr(1))
		case *parser.ClauseExprContext:
			return v.hasField(e, worklogFields, false) && !hasEmpty(e)
		}
		return false
	})
}

// hasEmpty — в условии есть EMPTY: IS EMPTY, = EMPTY или в списке IN.
func hasEmpty(node antlr.Tree) bool {
	if t, ok := node.(antlr.TerminalNode); ok {
		return t.GetSymbol().GetTokenType() == parser.AQLParserEMPTY
	}
	return slices.ContainsFunc(node.GetChildren(), hasEmpty)
}

// andParts раскрывает вложенные AND и скобки вокруг них.
func andParts(expr parser.IExprContext) []parser.IExprContext {
	switch e := expr.(type) {
	case *parser.ParenExprContext:
		return andParts(e.Expr())
	case *parser.AndExprContext:
		var parts []parser.IExprContext
		for _, child := range e.AllExpr() {
			parts = append(parts, andParts(child)...)
		}
		return parts
	}
	return []parser.IExprContext{expr}
}

// hasField — есть ли в поддереве условие по одному из полей; underNot — искать и внутри NOT.
func (v *Visitor) hasField(node antlr.Tree, fields []string, underNot bool) bool {
	switch n := node.(type) {
	case *parser.NotExprContext:
		if !underNot {
			return false
		}
	case *parser.FieldContext:
		name, _ := n.Accept(v).(string)
		return slices.Contains(fields, canonicalField(name))
	}
	return slices.ContainsFunc(node.GetChildren(), func(child antlr.Tree) bool {
		return v.hasField(child, fields, underNot)
	})
}

// timeTracked — cond только для задач проектов с включённым учётом времени.
func (v *Visitor) timeTracked(cond *gorm.DB) *gorm.DB {
	projects := v.newQuery().Model(&dao.Project{}).Select("id").Where("time_tracking_enabled = true")
	return v.newQuery().Where("issues.project_id IN (?)", projects).Where(cond)
}

func worklogDateCmp(v *Visitor, op int, value any) (*gorm.DB, error) {
	day, err := v.dayText(value)
	if err != nil {
		return nil, err
	}
	expr := mapCmpExpr(op, "worklogs.work_date", day)
	if expr == nil {
		return nil, ErrDateOperator
	}
	return v.newQuery().Where(expr), nil
}

// worklogCommentCmp — ~ ищет подстроку без учёта регистра, !~ — запись без неё.
func worklogCommentCmp(v *Visitor, op int, value any) (*gorm.DB, error) {
	if op != parser.AQLParserLIKE && op != parser.AQLParserNOT_LIKE {
		return nil, ErrTextOperator
	}
	text, err := likeText(value)
	if err != nil {
		return nil, err
	}
	cond := v.newQuery().Where("worklogs.comment ILIKE ?", utils.PrepareSearchRequest(text))
	if op == parser.AQLParserNOT_LIKE {
		return v.not(cond), nil
	}
	return cond, nil
}

func timeSpentCmp(v *Visitor, op int, value any) (*gorm.DB, error) {
	minutes, err := v.workMinutes(value)
	if err != nil {
		return nil, err
	}
	expr := mapCmpExpr(op, "issues.worklog_sum", minutes)
	if expr == nil {
		return nil, ErrTimeSpentOperator
	}
	return v.newQuery().Where(expr), nil
}

// workMinutes — длительность в минутах; день и неделя — рабочие, из настроек пользователя.
func (v *Visitor) workMinutes(value any) (int, error) {
	if value == 0 {
		return 0, nil
	}
	d, ok := value.(Duration)
	if !ok {
		return 0, ErrTimeSpent
	}

	units := maps.Clone(minutesPerUnit)
	day, week := time.Duration(v.currentUser.WorkdayMinutes), time.Duration(v.currentUser.WorkweekMinutes)
	units["d"], units["д"] = day, day
	units["w"], units["нед"], units["н"] = week, week, week

	d, err := parseDurationUnits(d.raw, units)
	if err != nil {
		return 0, err
	}
	if d.Months != 0 || d.Fixed < 0 {
		return 0, ErrTimeSpent
	}
	return int(math.Round(d.Fixed.Minutes())), nil
}
