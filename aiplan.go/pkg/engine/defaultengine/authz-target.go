package defaultengine

import (
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
)

// authorizeTarget — правила, которые нельзя проверить до загрузки объекта
// действия: они смотрят на саму сущность, а не только на роль и задачу.
//
// Второе значение false — для этого действия правила по объекту нет,
// решение принимается обычным порядком.
func (e *Engine) authorizeTarget(req engine.AuthzRequest) (engine.Verdict, bool) {
	if req.Target == nil {
		return engine.Default, false
	}

	switch req.Action {
	case engine.ActionIssueCommentUpdate:
		comment, ok := engine.TargetAs[*dao.IssueComment](req)
		if !ok {
			return engine.Default, false
		}
		// Править комментарий может только его автор — роль не помогает.
		return verdict(isCommentAuthor(comment, req.Subject)), true

	case engine.ActionIssueCommentDelete:
		comment, ok := engine.TargetAs[*dao.IssueComment](req)
		if !ok {
			return engine.Default, false
		}
		// Удалить — автор либо администратор проекта.
		return verdict(isCommentAuthor(comment, req.Subject) || isProjectAdmin(req.Subject)), true

	case engine.ActionIssueDelete:
		issue, ok := engine.TargetAs[*dao.Issue](req)
		if !ok {
			return engine.Default, false
		}
		return e.authorizeIssueDelete(issue, req.Subject), true

	case engine.ActionIssueSetProperty:
		tpl, ok := engine.TargetAs[*dao.ProjectPropertyTemplate](req)
		if !ok {
			return engine.Default, false
		}
		// Роль шаблона только сужает: кому поле не по editor_role — отказ,
		// остальным решает общее правило (автор, администратор, настройки
		// проекта), как и при проверке до объекта.
		if projectRole(req.Subject) < tpl.EditorRole {
			forbidden := apierrors.ErrPropertySetForbidden
			return engine.Verdict{Decision: engine.DecisionDeny, Error: &forbidden}, true
		}
		return engine.Default, false

	case engine.ActionIssueWorklogCreate:
		worklog, ok := engine.TargetAs[*dao.Worklog](req)
		if !ok {
			return engine.Default, false
		}
		// За себя — общее правило записи; за другого — только администратор проекта.
		if user := req.Subject.User(); user != nil && worklog.UserId == user.ID {
			return engine.Default, false
		}
		return verdict(isProjectAdmin(req.Subject)), true

	case engine.ActionIssueWorklogUpdate, engine.ActionIssueWorklogDelete:
		worklog, ok := engine.TargetAs[*dao.Worklog](req)
		if !ok {
			return engine.Default, false
		}
		// Своя запись — общее правило правки; чужая — только администратор проекта.
		if user := req.Subject.User(); user != nil && worklog.UserId == user.ID {
			return engine.Default, false
		}
		return verdict(isProjectAdmin(req.Subject)), true

	case engine.ActionDocCommentUpdate:
		comment, ok := engine.TargetAs[*dao.DocComment](req)
		if !ok {
			return engine.Default, false
		}
		return verdict(isDocCommentAuthor(comment, req.Subject)), true

	case engine.ActionDocCommentDelete:
		comment, ok := engine.TargetAs[*dao.DocComment](req)
		if !ok {
			return engine.Default, false
		}
		return verdict(isDocCommentAuthor(comment, req.Subject) || isWorkspaceAdmin(req.Subject)), true
	}

	return engine.Default, false
}

// isDocCommentAuthor сообщает, оставил ли комментарий к документу текущий пользователь.
func isDocCommentAuthor(comment *dao.DocComment, s engine.Subject) bool {
	user := s.User()
	if user == nil || comment == nil {
		return false
	}
	return comment.ActorId.Valid && comment.ActorId.UUID == user.ID
}

// authorizeIssueDelete — удалять задачи может администратор проекта;
// автор — только свои и только если это разрешено настройками проекта.
func (e *Engine) authorizeIssueDelete(issue *dao.Issue, s engine.Subject) engine.Verdict {
	if isProjectAdmin(s) {
		return engine.Allow
	}

	user := s.User()
	if user == nil || issue.CreatedById != user.ID {
		return engine.Deny
	}

	project := s.Project()
	if project == nil {
		return engine.Deny
	}
	return verdict(project.IssueDeletionAllowed)
}

// isCommentAuthor сообщает, оставил ли комментарий текущий пользователь.
func isCommentAuthor(comment *dao.IssueComment, s engine.Subject) bool {
	user := s.User()
	if user == nil || comment == nil {
		return false
	}
	return comment.ActorId.Valid && comment.ActorId.UUID == user.ID
}

// isProjectAdmin сообщает, администрирует ли пользователь проект.
func isProjectAdmin(s engine.Subject) bool {
	pm := s.ProjectMember()
	return pm != nil && pm.Role == types.AdminRole
}

// projectRole — роль пользователя в проекте; не участник — 0.
func projectRole(s engine.Subject) int {
	if pm := s.ProjectMember(); pm != nil {
		return pm.Role
	}
	return 0
}

// bypassesRules сообщает, свободен ли пользователь от хуков и переходов
// статусов: администратор проекта, пока настройка admin_rules_enforced
// не распространила правила и на него.
func bypassesRules(s engine.Subject) bool {
	if !isProjectAdmin(s) {
		return false
	}
	project := s.Project()
	return project == nil || !project.AdminRulesEnforced
}

// verdict переводит булево решение в вердикт.
func verdict(allowed bool) engine.Verdict {
	if allowed {
		return engine.Allow
	}
	return engine.Deny
}
