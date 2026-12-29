// Package apierrors определяет типизированные ошибки API с поддержкой
// локализации (английский + русский) и HTTP-статусов.
//
// Каждая ошибка имеет:
//   - Code — уникальный числовой код для идентификации на клиенте
//   - StatusCode — HTTP-статус для ответа (400, 401, 403, 404, 409, ...)
//   - Err — сообщение на английском
//   - RuErr — сообщение на русском
//
// Коды сгруппированы по доменам:
//   - 1xxx — аутентификация и сессии
//   - 2xxx — рабочие пространства
//   - 3xxx — проекты, формы, документы, спринты
//   - 4xxx — задачи (issues)
//   - 5xxx — валидация
//   - 6xxx — пользователи
//   - 7xxx — интеграции
//   - 8xxx — импорт
//   - 9xxx — администрирование
//   - 10xxx — Git
//   - 11xxx — SSH
package apierrors

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	tusd "github.com/tus/tusd/v2/pkg/handler"
)

type DefinedError struct {
	Code       int    `json:"code"`
	StatusCode int    `json:"-"`
	Err        string `json:"error"`
	RuErr      string `json:"ru_error,omitempty"`
}

func (e DefinedError) Error() string {
	return e.Err
}

func (e DefinedError) TusdError() tusd.Error {
	b, _ := json.Marshal(e)
	return tusd.Error{
		HTTPResponse: tusd.HTTPResponse{
			StatusCode: e.StatusCode,
			Body:       string(b),
			Header: tusd.HTTPHeader{
				"Content-Type": "application/json",
			},
		},
	}
}

func (e DefinedError) WithFormattedMessage(args ...any) DefinedError {
	if len(args) > 0 {
		e.Err = fmt.Sprintf(e.Err, args...)
		e.RuErr = fmt.Sprintf(e.RuErr, args...)
	} else {
		e.Err = strings.Replace(e.Err, "%s", "", -1)
		e.RuErr = strings.Replace(e.RuErr, "%s", "", -1)
	}
	return e
}

func (e DefinedError) MCPError(hints ...string) *mcp.CallToolResult {
	res := &mcp.CallToolResult{
		Content: []mcp.Content{
			mcp.TextContent{
				Type: mcp.ContentTypeText,
				Text: fmt.Sprintf("Error code: %d", e.Code),
			},
			mcp.TextContent{
				Type: mcp.ContentTypeText,
				Text: e.RuErr,
			},
		},
		StructuredContent: e,
		IsError:           true,
	}

	if len(hints) > 0 {
		res.Content = append(res.Content,
			mcp.TextContent{
				Type: mcp.ContentTypeText,
				Text: fmt.Sprintf("Error hints: %s", strings.Join(hints, ", ")),
			},
		)
	}

	return res
}

const (
	AttachmentsZipMaxSizeMB = 500
)

var (
	// 1*** - auth errors
	ErrFailedLogin              = DefinedError{Code: 1001, StatusCode: http.StatusUnauthorized, Err: "invalid credentials", RuErr: "Неправильный email или пароль"}
	ErrCaptchaFail              = DefinedError{Code: 1002, StatusCode: http.StatusUnauthorized, Err: "invalid captcha", RuErr: "Капча введена неверно"}
	ErrLoginCredentialsRequired = DefinedError{Code: 1003, StatusCode: http.StatusUnauthorized, Err: "both email and password are required", RuErr: "Поля email и пароль не могут быть пустыми"}
	ErrLoginTriesExceed         = DefinedError{Code: 1004, StatusCode: http.StatusUnauthorized, Err: "login tries exceed, your account is blocked", RuErr: "Учетная запись заблокирована"}
	ErrIntegrationLogin         = DefinedError{Code: 1005, StatusCode: http.StatusUnauthorized, Err: "integration login is prohibited", RuErr: "Некорректные данные авторизации"}
	ErrSignupDisabled           = DefinedError{Code: 1006, StatusCode: http.StatusForbidden, Err: "sign up disabled", RuErr: "Регистрация отключена администратором"}
	ErrAccessTokenRequired      = DefinedError{Code: 1007, Err: "access token is required", RuErr: "Требуется токен доступа"}
	ErrUserAlreadyExist         = DefinedError{Code: 1008, Err: "user already exist", RuErr: "Пользователь с указанным email уже зарегистрирован в системе"}
	ErrBlockedUntil             = DefinedError{Code: 1009, StatusCode: http.StatusUnauthorized, Err: "blocked until %s", RuErr: "Учетная запись заблокирована до %s"}
	ErrNewUserMailFailed        = DefinedError{Code: 1010, Err: "failed to deliver email with password to new user", RuErr: "Не удалось отправить пароль на указанную почту. Проверьте корректность указанного адреса"}
	ErrRequestTimeout           = DefinedError{Code: 1000, StatusCode: http.StatusRequestTimeout, Err: "request timeout", RuErr: "Время ожидания запроса истекло, повторите позже"}

	// 11** - session errors
	ErrRefreshTokenRequired = DefinedError{Code: 1101, StatusCode: http.StatusUnauthorized, Err: "refresh token is required", RuErr: "Требуется токен обновления"}
	ErrTokenExpired         = DefinedError{Code: 1102, StatusCode: http.StatusUnauthorized, Err: "token expired", RuErr: "Срок действия токена истек"}
	ErrTokenInvalid         = DefinedError{Code: 1103, StatusCode: http.StatusUnauthorized, Err: "invalid token", RuErr: "Неверный токен"}
	ErrSessionReset         = DefinedError{Code: 1104, StatusCode: http.StatusUnauthorized, Err: "user session reset", RuErr: "Пользовательская сессия сброшена"}
	ErrRateLimitExceed      = DefinedError{Code: 1105, StatusCode: http.StatusTooManyRequests, Err: "requests limit exceed", RuErr: "Слишком частые запросы"}

	// 2*** - workspace errors
	ErrWorkspaceConflict                 = DefinedError{Code: 2001, StatusCode: http.StatusConflict, Err: "workspace already exists", RuErr: "Такое рабочее пространство уже существует"}
	ErrWorkspaceAdminNotFound            = DefinedError{Code: 2002, StatusCode: http.StatusNotFound, Err: "workspace admin not found", RuErr: "Администратор рабочей области не найден"}
	ErrPermissionChangeWorkspaceOwner    = DefinedError{Code: 2003, StatusCode: http.StatusForbidden, Err: "change of workspace owner is forbidden", RuErr: "У вас недостаточно прав для изменения владельца рабочего пространства"}
	ErrDeleteWorkspaceForbidden          = DefinedError{Code: 2004, StatusCode: http.StatusForbidden, Err: "deletion of workspace is forbidden", RuErr: "У вас недостаточно прав на удаление рабочего пространства"}
	ErrWorkspaceNotFound                 = DefinedError{Code: 2005, StatusCode: http.StatusNotFound, Err: "workspace not found", RuErr: "Рабочее пространство не найдено"}
	ErrUpdateOwnerForbidden              = DefinedError{Code: 2006, StatusCode: http.StatusForbidden, Err: "update of owner user is forbidden", RuErr: "У вас недостаточно прав на изменение владельца пространства"}
	ErrUpdateOwnUserForbidden            = DefinedError{Code: 2007, StatusCode: http.StatusForbidden, Err: "updating your own user is forbidden", RuErr: "У вас недостаточно прав на изменение собственных параметров"}
	ErrUpdateHigherRoleUserForbidden     = DefinedError{Code: 2008, StatusCode: http.StatusForbidden, Err: "cannot update user with a higher role than your own", RuErr: "У вас недостаточно прав для изменения пользователя с более высокой ролью, чем ваша"}
	ErrNotEnoughRights                   = DefinedError{Code: 2009, StatusCode: http.StatusForbidden, Err: "not enough rights", RuErr: "У вас недостаточно прав для выполнения этого действия"}
	ErrMemberAlreadyHasEmail             = DefinedError{Code: 2010, StatusCode: http.StatusBadRequest, Err: "member already has email", RuErr: "Поле Email не может быть пустым"}
	ErrCannotRemoveHigherRoleUser        = DefinedError{Code: 2011, StatusCode: http.StatusForbidden, Err: "you cannot remove a user having a higher role than you", RuErr: "У вас недостаточно прав для удаления пользователя с более высокой ролью, чем ваша"}
	ErrWorkspaceNameRequired             = DefinedError{Code: 2012, StatusCode: http.StatusBadRequest, Err: "workspace must have a name", RuErr: "Поле Имя проекта не может быть пустым"}
	ErrForbiddenSlug                     = DefinedError{Code: 2013, StatusCode: http.StatusBadRequest, Err: "forbidden slug", RuErr: "Индикатор содержит недопустимые символы"}
	ErrWorkspaceSlugConflict             = DefinedError{Code: 2014, StatusCode: http.StatusConflict, Err: "workspace with that slug already exists", RuErr: "Пространство с таким идентификатором уже существует"}
	ErrCannotUpdateWorkspaceAdmin        = DefinedError{Code: 2015, StatusCode: http.StatusForbidden, Err: "you cannot update workspace admin", RuErr: "У вас недостаточно прав на изменение администратора пространства"}
	ErrCannotDeleteWorkspaceAdmin        = DefinedError{Code: 2016, StatusCode: http.StatusForbidden, Err: "you cannot delete workspace admin", RuErr: "У вас недостаточно прав на удаление администратора пространства"}
	ErrTargetWorkspaceNotFoundOrNotAdmin = DefinedError{Code: 2017, StatusCode: http.StatusNotFound, Err: "target workspace does not exist or you are not an admin", RuErr: "Импортированное рабочее пространство не существует или вы не являетесь администратор"}
	ErrWorkspaceRoleRequired             = DefinedError{Code: 2018, StatusCode: http.StatusBadRequest, Err: "workspace role must be specified", RuErr: "Указана некорректная роль участника"}
	ErrInviteMemberExist                 = DefinedError{Code: 2019, StatusCode: http.StatusBadRequest, Err: "workspace member already is exists", RuErr: "Пользователь уже является участником данного пространства"}
	ErrCannotRemoveSelfFromWorkspace     = DefinedError{Code: 2020, StatusCode: http.StatusBadRequest, Err: "you cannot remove yourself from the workspace", RuErr: "У вас недостаточно прав на удаление себя из пространства"}
	ErrWorkspaceLimitExceed              = DefinedError{Code: 2021, StatusCode: http.StatusPaymentRequired, Err: "workspace limit exceed", RuErr: "Количество ваших пространств достигло лимита бесплатной версии"}
	ErrWorkspaceAdminRoleRequired        = DefinedError{Code: 2030, StatusCode: http.StatusForbidden, Err: "workspace admin role is required", RuErr: "У вас недостаточно прав. Для действия необходима роль администратора пространства"}
	ErrWorkspaceMemberNotFound           = DefinedError{Code: 2031, StatusCode: http.StatusBadRequest, Err: "workspace member not found", RuErr: "Пользователь не является участником данного пространства"}
	ErrWorkspaceForbidden                = DefinedError{Code: 2032, StatusCode: http.StatusForbidden, Err: "not have permissions to perform this action", RuErr: "Недостаточно прав для совершения действия"}
	ErrIntegrationNotFound               = DefinedError{Code: 2033, StatusCode: http.StatusNotFound, Err: "integration not found", RuErr: "Запрашиваемой интеграции не существует"}
	ErrChangeWorkspaceOwner              = DefinedError{Code: 2034, StatusCode: http.StatusBadRequest, Err: "error change of workspace owner", RuErr: "Не получилось изменить владельца пространства"}
	ErrDeleteLastWorkspaceMember         = DefinedError{Code: 2035, StatusCode: http.StatusBadRequest, Err: "cannot delete the last workspace member", RuErr: "Невозможно удалить последнего участника пространства"}
	ErrInvitesExceed                     = DefinedError{Code: 2036, StatusCode: http.StatusPaymentRequired, Err: "you invites limit exceed", RuErr: "Лимит на участников пространства исчерпан. Обновите ваш тарифный план для подключения дополнительный участников"}

	// 22** - команды пространства
	ErrTeamNotFound       = DefinedError{Code: 2201, StatusCode: http.StatusNotFound, Err: "team not found", RuErr: "Команда не найдена"}
	ErrTeamBadRequest     = DefinedError{Code: 2202, StatusCode: http.StatusBadRequest, Err: "team requires a name up to 100 characters", RuErr: "Укажите название команды до 100 символов"}
	ErrTeamNameExists     = DefinedError{Code: 2203, StatusCode: http.StatusConflict, Err: "team with this name already exists", RuErr: "Команда с таким названием уже есть"}
	ErrTeamRoleNotFound   = DefinedError{Code: 2204, StatusCode: http.StatusNotFound, Err: "team role not found", RuErr: "Роль не найдена"}
	ErrTeamRoleBadRequest = DefinedError{Code: 2205, StatusCode: http.StatusBadRequest, Err: "team role requires a name up to 100 characters", RuErr: "Укажите название роли до 100 символов"}
	ErrTeamRoleNameExists = DefinedError{Code: 2206, StatusCode: http.StatusConflict, Err: "team role with this name already exists", RuErr: "Роль с таким названием уже есть"}
	ErrTeamMemberNotFound = DefinedError{Code: 2207, StatusCode: http.StatusNotFound, Err: "team member not found", RuErr: "Пользователь не состоит в команде"}
	ErrTeamMemberExists   = DefinedError{Code: 2208, StatusCode: http.StatusConflict, Err: "user is already a team member", RuErr: "Пользователь уже состоит в команде"}

	// 3*** - project errors
	ErrProjectConflict                   = DefinedError{Code: 3001, StatusCode: http.StatusConflict, Err: "project already exists", RuErr: "Такой проект уже существует"}
	ErrProjectAdminNotFound              = DefinedError{Code: 3002, StatusCode: http.StatusNotFound, Err: "project admin not found", RuErr: "Администратор проекта не найден"}
	ErrChangeProjectLeadForbidden        = DefinedError{Code: 3003, StatusCode: http.StatusForbidden, Err: "change of project lead is forbidden", RuErr: "У вас недостаточно прав на изменение лидера проекта"}
	ErrDeleteProjectForbidden            = DefinedError{Code: 3004, StatusCode: http.StatusForbidden, Err: "deletion of project is forbidden", RuErr: "У вас недостаточно прав на удаление проекта"}
	ErrProjectIdentifierRequired         = DefinedError{Code: 3005, StatusCode: http.StatusBadRequest, Err: "project identifier is required", RuErr: "Поле индикатор проекта не может быть пустым"}
	ErrProjectIdentifierConflict         = DefinedError{Code: 3006, StatusCode: http.StatusConflict, Err: "project with this identifier exists", RuErr: "Проект с таким идентификатором уже существует"}
	ErrChangeLeadRoleForbidden           = DefinedError{Code: 3007, StatusCode: http.StatusForbidden, Err: "change of lead role is forbidden", RuErr: "У вас недостаточно прав на изменение роли лидера проекта"}
	ErrCannotUpdateHigherRole            = DefinedError{Code: 3008, StatusCode: http.StatusForbidden, Err: "you cannot update a role that is higher than your own role", RuErr: "У вас недостаточно прав для изменения пользователя с более высокой ролью, чем ваша"}
	ErrCannotRemoveProjectLead           = DefinedError{Code: 3009, StatusCode: http.StatusBadRequest, Err: "cannot remove project lead from project", RuErr: "У вас недостаточно прав на удаление лидера проекта из проекта"}
	ErrCannotRemoveSelfFromProject       = DefinedError{Code: 3010, StatusCode: http.StatusBadRequest, Err: "you cannot remove yourself from the project", RuErr: "У вас недостаточно прав на удаление себя из проекта"}
	ErrCannotRemoveHigherRoleUserProject = DefinedError{Code: 3011, StatusCode: http.StatusForbidden, Err: "you cannot remove a user having a higher role than you", RuErr: "У вас недостаточно прав для удаления пользователя с более высокой ролью, чем ваша"}
	ErrRoleAndMemberIDRequired           = DefinedError{Code: 3012, StatusCode: http.StatusBadRequest, Err: "role and member ID are required", RuErr: "Необходимо указать роль и ID пользователя"}
	ErrUserNotInWorkspace                = DefinedError{Code: 3013, StatusCode: http.StatusBadRequest, Err: "user is not a member of the workspace. Invite the user to the workspace to add them to the project", RuErr: "Пользователь не является участником рабочего пространства. Необходимо добавить пользователя в рабочее пространство, а затем добавить его в проект"}
	ErrUserAlreadyInProject              = DefinedError{Code: 3014, StatusCode: http.StatusBadRequest, Err: "user is already a member of the project", RuErr: "Пользователь уже является участником проекта"}
	ErrProjectIsPrivate                  = DefinedError{Code: 3015, StatusCode: http.StatusForbidden, Err: "this is a private project %s", RuErr: "У вас недостаточно прав доступа к выбранному проекту %s"}
	ErrTagAlreadyExists                  = DefinedError{Code: 3016, StatusCode: http.StatusConflict, Err: "tag already exists in this project", RuErr: "Тег с таким именем и цветом уже создан в проекте"}
	ErrAlreadyImportingProject           = DefinedError{Code: 3017, StatusCode: http.StatusConflict, Err: "you are already importing another project", RuErr: "Вы уже импортируете другой проект"}
	ErrInvalidProjectViewProps           = DefinedError{Code: 3019, StatusCode: http.StatusBadRequest, Err: "invalid project view properties %s", RuErr: "Указаны некорректные параметры настроек проекта (%s)"}
	ErrProjectMemberNotFound             = DefinedError{Code: 3020, StatusCode: http.StatusBadRequest, Err: "project member not found", RuErr: "Участник проекта не найден"}
	ErrProjectNotFound                   = DefinedError{Code: 3021, StatusCode: http.StatusNotFound, Err: "project not found", RuErr: "Проект не найден"}
	ErrProjectLimitExceed                = DefinedError{Code: 3022, StatusCode: http.StatusPaymentRequired, Err: "project limit exceed", RuErr: "Количество ваших проектов достигло лимита бесплатной версии"}
	ErrProjectForbidden                  = DefinedError{Code: 3023, StatusCode: http.StatusForbidden, Err: "not have permissions to perform this action", RuErr: "Недостаточно прав для совершения действия"}
	ErrProjectStateNotFound              = DefinedError{Code: 3024, StatusCode: http.StatusBadRequest, Err: "state not found", RuErr: "Статус не найден"}
	ErrProjectStateInvalidSeqId          = DefinedError{Code: 3025, StatusCode: http.StatusBadRequest, Err: "invalid state SeqId", RuErr: "Неверный порядковый номер статуса в группе"}
	ErrProjectGroupNotFound              = DefinedError{Code: 3026, StatusCode: http.StatusNotFound, Err: "status group not found", RuErr: "Группа статусов не найдена"}
	ErrChangeProjectLead                 = DefinedError{Code: 3027, StatusCode: http.StatusBadRequest, Err: "error change of project lead", RuErr: "Не получилось изменить владельца проекта"}
	ErrIssueTemplateNotFound             = DefinedError{Code: 3028, StatusCode: http.StatusNotFound, Err: "issue template not found", RuErr: "Шаблон задачи не найден"}
	ErrIssueTemplateDuplicatedName       = DefinedError{Code: 3029, StatusCode: http.StatusConflict, Err: "issue template name already exist", RuErr: "Шаблон задачи с таким именем уже существует"}
	ErrAttachmentIsTooBig                = DefinedError{Code: 3030, StatusCode: http.StatusRequestEntityTooLarge, Err: "attachment size exceed 4GB size", RuErr: "Размер вложения не должен превышать 4ГБ"}
	ErrProjectDefaultStateRequired       = DefinedError{Code: 3031, StatusCode: http.StatusBadRequest, Err: "project default state is required", RuErr: "В проекте должен быть статус по умолчанию"}
	ErrProjectArchived                   = DefinedError{Code: 3032, StatusCode: http.StatusLocked, Err: "project archived", RuErr: "Данный проект заархивирован, доступны только операции на чтение"}

	// 32** - form errors
	ErrFormNotFound           = DefinedError{Code: 3201, StatusCode: http.StatusNotFound, Err: "form not found", RuErr: "Форма не найдена"}
	ErrFormAnswerForbidden    = DefinedError{Code: 3202, StatusCode: http.StatusForbidden, Err: "access to the form requires authorization", RuErr: "Для доступа к форме необходимо пройти авторизацию"}
	ErrFormForbidden          = DefinedError{Code: 3203, StatusCode: http.StatusForbidden, Err: "not allowed for current role", RuErr: "У вас недостаточно прав для выполнения действия"}
	ErrFormBadConvertRequest  = DefinedError{Code: 3204, StatusCode: http.StatusBadRequest, Err: "bad request, field: '%s'", RuErr: "При создании/обновлении формы передан неверный тип поля: '%s'"}
	ErrFormBadRequest         = DefinedError{Code: 3205, StatusCode: http.StatusBadRequest, Err: "bad request", RuErr: "Некорректный запрос"}
	ErrFormRequestValidate    = DefinedError{Code: 3206, StatusCode: http.StatusBadRequest, Err: "validation error", RuErr: "Введены некорректные данные"}
	ErrFormCheckFields        = DefinedError{Code: 3207, StatusCode: http.StatusBadRequest, Err: "fields request error: '%s'", RuErr: "При создании формы задан неподдерживаемый тип поля: '%s"}
	ErrFormCheckAnswers       = DefinedError{Code: 3208, StatusCode: http.StatusBadRequest, Err: "required field missing or wrong type", RuErr: "При отправке ответа на форму не заполнены обязательные поля или выбран не соответствующий тип значения"}
	ErrFormEmptyAnswers       = DefinedError{Code: 3209, StatusCode: http.StatusBadRequest, Err: "empty answers", RuErr: "Для сохранения формы необходимо заполнить поля с ответами"}
	ErrFormAnswerNotFound     = DefinedError{Code: 3210, StatusCode: http.StatusNotFound, Err: "answer not found", RuErr: "Ответ не найден"}
	ErrFormAnswerEnd          = DefinedError{Code: 3211, StatusCode: http.StatusBadRequest, Err: "form is closed", RuErr: "Форма закрыта"}
	ErrLenAnswers             = DefinedError{Code: 3212, StatusCode: http.StatusBadRequest, Err: "incorrect number of answers", RuErr: "Некорректное количество ответов"}
	ErrFormEndDate            = DefinedError{Code: 3213, StatusCode: http.StatusBadRequest, Err: "the form cannot be created with a closed date", RuErr: "Форма не может быть создана с завершенной датой"}
	ErrFormAttachmentNotFound = DefinedError{Code: 3214, StatusCode: http.StatusBadRequest, Err: "file not found by the provided UUID", RuErr: "Файл по указанному UUID не найден"}
	ErrAttachmentInUse        = DefinedError{Code: 3215, StatusCode: http.StatusConflict, Err: "cannot delete file: it is linked to a form answer", RuErr: "Невозможно удалить файл — он привязан к ответу формы"}
	ErrFormDependOn           = DefinedError{Code: 3216, StatusCode: http.StatusBadRequest, Err: "depend_on field has invalid value", RuErr: "Значение зависимого поля не соответствует требованиям"}
	ErrFormPropertyMapping    = DefinedError{Code: 3217, StatusCode: http.StatusBadRequest, Err: "invalid property mapping: %s", RuErr: "Некорректная привязка поля формы к дополнительному параметру: %s"}

	// 34** - doc errors
	ErrDocNotFound            = DefinedError{Code: 3401, StatusCode: http.StatusNotFound, Err: "doc not found", RuErr: "Документ не найден"}
	ErrDocUpdateForbidden     = DefinedError{Code: 3402, StatusCode: http.StatusForbidden, Err: "insufficient permissions or not the author", RuErr: "У вас недостаточно прав для изменения документа"}
	ErrDocDeleteHasChild      = DefinedError{Code: 3403, StatusCode: http.StatusForbidden, Err: "doc has child", RuErr: "Невозможно удалить, есть дочерние документы"}
	ErrDocBadRequest          = DefinedError{Code: 3404, StatusCode: http.StatusBadRequest, Err: "bad request", RuErr: "Некорректный запрос"}
	ErrDocCommentNotFound     = DefinedError{Code: 3405, StatusCode: http.StatusNotFound, Err: "doc comment not found", RuErr: "Не найден комментарий"}
	ErrDocRequestValidate     = DefinedError{Code: 3406, StatusCode: http.StatusBadRequest, Err: "validation error", RuErr: "Введены некорректные данные"}
	ErrDocForbidden           = DefinedError{Code: 3407, StatusCode: http.StatusForbidden, Err: "not have permissions to perform this action", RuErr: "Недостаточно прав для совершения действия"}
	ErrDocCommentBadRequest   = DefinedError{Code: 3408, StatusCode: http.StatusBadRequest, Err: "bad request", RuErr: "Некорректный запрос"}
	ErrDocAttachmentNotFound  = DefinedError{Code: 3409, StatusCode: http.StatusNotFound, Err: "doc attachment not found", RuErr: "Не найдено вложение"}
	ErrDocOrderBadRequest     = DefinedError{Code: 3410, StatusCode: http.StatusBadRequest, Err: "there is a document sequence error in the request", RuErr: "ошибка последовательности документов"}
	ErrDocRoleLowerThanParent = DefinedError{Code: 3411, StatusCode: http.StatusBadRequest, Err: "current document role must not be lower than parent document role", RuErr: "Роль доступа к текущему документу не может быть ниже родительского документа"}
	ErrDocRoleHigherThanChild = DefinedError{Code: 3412, StatusCode: http.StatusBadRequest, Err: "current document role must not be higher than child document role", RuErr: "Роль доступа к текущему документу не может быть выше чем у дочернего документа"}
	ErrDocMoveIntoOwnChild    = DefinedError{Code: 3413, StatusCode: http.StatusBadRequest, Err: "cannot move document into its own child", RuErr: "Невозможно переместить документ в его же дочерний"}
	ErrDocCommentEmpty        = DefinedError{Code: 3414, StatusCode: http.StatusBadRequest, Err: "comment is empty", RuErr: "Попытка отправить пустой комментарий"}

	// 36** - sprint errors
	ErrSprintNotFound          = DefinedError{Code: 3601, StatusCode: http.StatusNotFound, Err: "sprint not found", RuErr: "Спринт не найден"}
	ErrSprintUpdateForbidden   = DefinedError{Code: 3602, StatusCode: http.StatusForbidden, Err: "insufficient permissions or not the author", RuErr: "У вас недостаточно прав для внесения изменения в спринт"}
	ErrSprintForbidden         = DefinedError{Code: 3603, StatusCode: http.StatusForbidden, Err: "not have permissions to perform this action", RuErr: "Недостаточно прав для совершения действия"}
	ErrSprintBadRequest        = DefinedError{Code: 3604, StatusCode: http.StatusBadRequest, Err: "bad request", RuErr: "Некорректный запрос"}
	ErrSprintRequestValidate   = DefinedError{Code: 3605, StatusCode: http.StatusBadRequest, Err: "validation error", RuErr: "Введены некорректные данные"}
	ErrInvalidSprintViewProps  = DefinedError{Code: 3606, StatusCode: http.StatusBadRequest, Err: "invalid sprint view properties %s", RuErr: "Указаны некорректные параметры настроек спринта (%s)"}
	ErrInvalidSprintTimeWindow = DefinedError{Code: 3607, StatusCode: http.StatusBadRequest, Err: "invalid sprint time window", RuErr: "Некорректный период спринта"}
	ErrSprintFolderDelete      = DefinedError{Code: 3608, StatusCode: http.StatusBadRequest, Err: "cannot delete folder that contains sprints", RuErr: "Нельзя удалить папку, в которой есть добавленные спринты"}
	ErrSprintFolderExists      = DefinedError{Code: 3609, StatusCode: http.StatusConflict, Err: "a sprint folder with this name already exists", RuErr: "Папка с таким именем уже существует"}

	// 4*** - issue errors
	ErrIssueNotFound                   = DefinedError{Code: 4001, StatusCode: http.StatusNotFound, Err: "issue not found", RuErr: "Задача не найдена"}
	ErrDeleteIssueForbidden            = DefinedError{Code: 4002, StatusCode: http.StatusForbidden, Err: "only admin and author can delete issue", RuErr: "У вас недостаточно прав для удаления задачи"}
	ErrStateAlreadyExists              = DefinedError{Code: 4004, StatusCode: http.StatusConflict, Err: "this state already exists", RuErr: "Статус с таким именем и цветом уже создан в проекте"}
	ErrDefaultStateCannotBeDeleted     = DefinedError{Code: 4005, StatusCode: http.StatusBadRequest, Err: "default state cannot be deleted", RuErr: "Удаление статуса по умолчанию невозможно"}
	ErrStateNotEmptyCannotDelete       = DefinedError{Code: 4006, StatusCode: http.StatusBadRequest, Err: "the state is not empty, only empty states can be deleted", RuErr: "Удаление статуса, установленного для задачи, невозможно"}
	ErrCommentEditForbidden            = DefinedError{Code: 4007, StatusCode: http.StatusForbidden, Err: "insufficient privileges or not your comment", RuErr: "У вас недостаточно прав. Удаление или изменение комментария доступно только автору комментария"}
	ErrIssueUpdateForbidden            = DefinedError{Code: 4008, StatusCode: http.StatusForbidden, Err: "insufficient permissions or not the author", RuErr: "У вас недостаточно прав для изменения задачи"}
	ErrInvalidReaction                 = DefinedError{Code: 4009, StatusCode: http.StatusBadRequest, Err: "invalid reaction", RuErr: "Выбрана недопустимая реакция"}
	ErrTooManyComments                 = DefinedError{Code: 4010, StatusCode: http.StatusTooManyRequests, Err: "too many comments creation requests", RuErr: "Попытка отправить несколько комментариев подряд"}
	ErrIssueLimitExceed                = DefinedError{Code: 4011, StatusCode: http.StatusPaymentRequired, Err: "issue limit exceed", RuErr: "Количество ваших задач достигло лимита бесплатной версии"}
	ErrAssetsLimitExceed               = DefinedError{Code: 4012, StatusCode: http.StatusPaymentRequired, Err: "attachment limit exceed", RuErr: "Количество ваших вложений достигло лимита вашего плана"}
	ErrIssueNameEmpty                  = DefinedError{Code: 4013, StatusCode: http.StatusBadRequest, Err: "Empty issue name", RuErr: "Передано пустое имя задачи"}
	ErrPermissionParentIssue           = DefinedError{Code: 4081, StatusCode: http.StatusConflict, Err: "the user is neither author nor assignee of the task", RuErr: "Выбранная задача не может быть преобразована в подзадачу: вы не её автор и не исполнитель"}
	ErrIssueForbidden                  = DefinedError{Code: 4014, StatusCode: http.StatusForbidden, Err: "not have permissions to perform this action", RuErr: "Недостаточно прав для совершения действия"}
	ErrIssueCommentNotFound            = DefinedError{Code: 4015, StatusCode: http.StatusNotFound, Err: "issue comment not found", RuErr: "Комментарий не найден"}
	ErrTooHeavyAttachmentsZip          = DefinedError{Code: 4016, StatusCode: http.StatusRequestEntityTooLarge, Err: "attachments size exceed " + fmt.Sprint(AttachmentsZipMaxSizeMB) + "MB", RuErr: "Суммарный размер вложений превышает " + fmt.Sprint(AttachmentsZipMaxSizeMB) + "МБ"}
	ErrAttachmentsIncorrectMetadata    = DefinedError{Code: 4017, StatusCode: http.StatusBadRequest, Err: "incorrect attachment metadata", RuErr: "Ошибка клиента"}
	ErrChildDependency                 = DefinedError{Code: 4018, StatusCode: http.StatusBadRequest, Err: "cyclic dependency detected", RuErr: "Попытка создания циклической зависимости дочерних задач"}
	ErrIssueDescriptionLocked          = DefinedError{Code: 4019, StatusCode: http.StatusTooManyRequests, Err: "issue description locked by another user", RuErr: "Задача редактируется другим пользователем"}
	ErrIssueDescriptionNotLockedByUser = DefinedError{Code: 4020, StatusCode: http.StatusForbidden, Err: "you are not locking this issue description", RuErr: "Вы не редактируете сейчас эту задачу"}
	ErrIssueScriptFail                 = DefinedError{Code: 4021, StatusCode: http.StatusForbidden, Err: "prohibition of committing an action", RuErr: "Запрет на совершение действия"}
	ErrIssueCustomScriptFail           = DefinedError{Code: 4022, StatusCode: http.StatusForbidden, Err: "prohibition of committing an action", RuErr: "Запрет на совершение действия"}
	ErrUnsupportedGroup                = DefinedError{Code: 4023, StatusCode: http.StatusBadRequest, Err: "unsupported grouping param", RuErr: "Данный параметр не поддерживается для группировки"}
	ErrIssueTargetDateExp              = DefinedError{Code: 4024, StatusCode: http.StatusBadRequest, Err: "the date has already passed", RuErr: "Заданная дата уже прошла"}
	ErrIssueCommentEmpty               = DefinedError{Code: 4025, StatusCode: http.StatusBadRequest, Err: "comment is empty", RuErr: "Попытка отправить пустой комментарий"}
	ErrLabelNotEmptyCannotDelete       = DefinedError{Code: 4026, StatusCode: http.StatusBadRequest, Err: "the label is not empty, only empty label can be deleted", RuErr: "Удаление тега, установленного для задачи, невозможно"}
	ErrAQLQueryRequired                = DefinedError{Code: 4027, StatusCode: http.StatusBadRequest, Err: "aql query is required", RuErr: "Не передан запрос AQL"}
	ErrAQLQuery                        = DefinedError{Code: 4028, StatusCode: http.StatusBadRequest, Err: "invalid aql query", RuErr: "Ошибка в запросе AQL"}
	ErrIssueEstimateTime               = DefinedError{Code: 4029, StatusCode: http.StatusBadRequest, Err: "estimate must be a whole number of minutes from 0 to 600000 or null", RuErr: "Оценка задаётся целым числом минут от 0 до 600 000 или пустым значением"}
	ErrForbiddenState                  = DefinedError{Code: 4100, StatusCode: http.StatusBadRequest, Err: "state-flow blocks this change", RuErr: "Попытка установить статус не соответствующий бизнес-процессу"}

	// 45** - property template errors
	ErrPropertyTemplateNotFound        = DefinedError{Code: 4501, StatusCode: http.StatusNotFound, Err: "property template not found", RuErr: "Шаблон поля не найден"}
	ErrPropertyTemplateNameRequired    = DefinedError{Code: 4502, StatusCode: http.StatusBadRequest, Err: "property template name is required", RuErr: "Имя шаблона поля обязательно"}
	ErrPropertyTemplateTypeInvalid     = DefinedError{Code: 4503, StatusCode: http.StatusBadRequest, Err: "invalid property type, allowed: string, boolean, select, multiselect, link, lookup, date, datetime, number, file, user, users", RuErr: "Недопустимый тип поля, допустимы: string, boolean, select, multiselect, link, lookup, date, datetime, number, file, user, users"}
	ErrPropertyAlreadyExists           = DefinedError{Code: 4504, StatusCode: http.StatusConflict, Err: "property value for this template already exists", RuErr: "Значение для этого поля уже установлено"}
	ErrPropertyNotFound                = DefinedError{Code: 4505, StatusCode: http.StatusNotFound, Err: "property value not found", RuErr: "Значение поля не найдено"}
	ErrPropertySetForbidden            = DefinedError{Code: 4506, StatusCode: http.StatusForbidden, Err: "insufficient rights to set this property", RuErr: "Недостаточно прав для изменения поля"}
	ErrPropertyValueValidationFailed   = DefinedError{Code: 4507, StatusCode: http.StatusBadRequest, Err: "property value validation failed", RuErr: "Значение поля не прошло валидацию"}
	ErrPropertyTemplateOptionsRequired = DefinedError{Code: 4508, StatusCode: http.StatusBadRequest, Err: "options are required for select and multiselect types", RuErr: "Для типов select и multiselect требуются варианты выбора"}

	// 45** (продолжение) - справочники проекта
	ErrDictionaryNotFound                 = DefinedError{Code: 4509, StatusCode: http.StatusNotFound, Err: "dictionary not found", RuErr: "Справочник не найден"}
	ErrDictionaryNameRequired             = DefinedError{Code: 4510, StatusCode: http.StatusBadRequest, Err: "dictionary name is required", RuErr: "Имя справочника обязательно"}
	ErrDictionaryRowNotFound              = DefinedError{Code: 4511, StatusCode: http.StatusNotFound, Err: "dictionary row not found", RuErr: "Строка справочника не найдена"}
	ErrDictionaryRowValueRequired         = DefinedError{Code: 4512, StatusCode: http.StatusBadRequest, Err: "dictionary row value is required", RuErr: "Значение строки справочника обязательно"}
	ErrDictionaryInUse                    = DefinedError{Code: 4513, StatusCode: http.StatusConflict, Err: "dictionary is used by property templates", RuErr: "Справочник используется полями проекта — сначала удалите или измените эти поля"}
	ErrDictionaryRowInUse                 = DefinedError{Code: 4514, StatusCode: http.StatusConflict, Err: "dictionary row is referenced by issue properties, archive it instead", RuErr: "На строку справочника ссылаются значения в задачах — вместо удаления заархивируйте её"}
	ErrDictionaryImportTooLarge           = DefinedError{Code: 4515, StatusCode: http.StatusBadRequest, Err: "import exceeds the limit of %d rows", RuErr: "Импорт превышает лимит в %d строк"}
	ErrPropertyTemplateDictionaryRequired = DefinedError{Code: 4516, StatusCode: http.StatusBadRequest, Err: "existing project dictionary is required for lookup type", RuErr: "Для типа lookup требуется существующий справочник проекта"}
	ErrPropertyDependencyInvalid          = DefinedError{Code: 4517, StatusCode: http.StatusBadRequest, Err: "invalid property dependency: %s", RuErr: "Некорректная зависимость поля: %s"}
	ErrPropertyValueIncompatible          = DefinedError{Code: 4518, StatusCode: http.StatusBadRequest, Err: "value is not allowed by the parent property value", RuErr: "Значение недопустимо при текущем значении родительского параметра"}
	ErrPropertyValuesNotUnique            = DefinedError{Code: 4519, StatusCode: http.StatusBadRequest, Err: "property values must be unique", RuErr: "Значения параметра не должны повторяться"}
	ErrIssueTypeNotFound                  = DefinedError{Code: 4520, StatusCode: http.StatusNotFound, Err: "issue type not found", RuErr: "Тип задачи не найден"}
	ErrIssueTypeNameRequired              = DefinedError{Code: 4521, StatusCode: http.StatusBadRequest, Err: "issue type name is required", RuErr: "Имя типа задачи обязательно"}
	ErrIssueTypeInUse                     = DefinedError{Code: 4522, StatusCode: http.StatusConflict, Err: "issue type is used by issues", RuErr: "Тип задачи установлен у задач — удаление невозможно"}
	ErrPropertyRequired                   = DefinedError{Code: 4523, StatusCode: http.StatusBadRequest, Err: "property is required", RuErr: "Поле обязательно для заполнения"}
	ErrPropertyFileNotFound               = DefinedError{Code: 4524, StatusCode: http.StatusBadRequest, Err: "attachment not found in issue", RuErr: "Вложение не найдено в задаче"}
	ErrIssueRequiredPropertiesEmpty       = DefinedError{Code: 4525, StatusCode: http.StatusBadRequest, Err: "required properties are not filled: %s", RuErr: "Не заполнены обязательные поля: %s"}
	ErrPropertyRolesInvalid               = DefinedError{Code: 4526, StatusCode: http.StatusBadRequest, Err: "invalid property access roles", RuErr: "Недопустимые роли доступа к полю"}
	ErrPropertyUserNotMember              = DefinedError{Code: 4527, StatusCode: http.StatusBadRequest, Err: "user is not a member of the project", RuErr: "Пользователь не является участником проекта"}
	ErrDocPropertyTypeInvalid             = DefinedError{Code: 4528, StatusCode: http.StatusBadRequest, Err: "invalid doc property type, allowed: string, number, boolean", RuErr: "Недопустимый тип поля документа, допустимы: string, number, boolean"}
	ErrDocPropertyNameExists              = DefinedError{Code: 4529, StatusCode: http.StatusConflict, Err: "doc property with this name already exists", RuErr: "Поле документа с таким названием уже есть"}
	ErrDocPropertyTypeImmutable           = DefinedError{Code: 4530, StatusCode: http.StatusBadRequest, Err: "doc property type cannot be changed", RuErr: "Тип поля документа нельзя изменить"}
	ErrDocPropertyNameTooLong             = DefinedError{Code: 4531, StatusCode: http.StatusBadRequest, Err: "doc property name is too long", RuErr: "Слишком длинное название поля документа"}

	// 47** - записи работ (worklog)
	ErrWorklogBadRequest     = DefinedError{Code: 4701, StatusCode: http.StatusBadRequest, Err: "worklog requires a work date, from 1 minute to 168 hours and a comment up to 2000 characters", RuErr: "Укажите дату, время от 1 минуты до 168 часов и комментарий до 2000 символов"}
	ErrWorklogForbidden      = DefinedError{Code: 4702, StatusCode: http.StatusForbidden, Err: "only the issue assignee or author for themselves or a project admin can log work", RuErr: "Записывать работу может исполнитель или автор задачи за себя либо администратор проекта"}
	ErrWorklogBeforeIssue    = DefinedError{Code: 4703, StatusCode: http.StatusBadRequest, Err: "work date is earlier than the issue was created", RuErr: "Дата работы раньше дня создания задачи"}
	ErrWorklogNotFound       = DefinedError{Code: 4704, StatusCode: http.StatusNotFound, Err: "worklog not found", RuErr: "Запись работ не найдена"}
	ErrWorklogEditForbidden  = DefinedError{Code: 4705, StatusCode: http.StatusForbidden, Err: "only the user the work is logged for or a project admin can edit or delete a worklog", RuErr: "Править и удалять запись может тот, за кого она записана, или администратор проекта"}
	ErrTimeTrackingDisabled  = DefinedError{Code: 4706, StatusCode: http.StatusForbidden, Err: "time tracking is disabled in this project", RuErr: "Учёт времени в проекте выключен"}
	ErrWorklogRequired       = DefinedError{Code: 4707, StatusCode: http.StatusBadRequest, Err: "log the time spent to close the issue", RuErr: "Чтобы закрыть задачу, спишите потраченное время"}
	ErrWorklogWithoutClosing = DefinedError{Code: 4708, StatusCode: http.StatusBadRequest, Err: "a worklog can be sent with an issue update only when closing the issue", RuErr: "Списать время вместе с правкой можно только при закрытии задачи"}

	// 5*** - validation and other errors
	ErrInvalidEmail         = DefinedError{Code: 5001, StatusCode: http.StatusBadRequest, Err: "invalid email %s", RuErr: "Указан некорректный email %s"}
	ErrLimitTooHigh         = DefinedError{Code: 5002, StatusCode: http.StatusBadRequest, Err: "limit must be less than 100", RuErr: "Запрашиваемый список задач должен состоящий не более чем из 100 элементов"}
	ErrUnsupportedSortParam = DefinedError{Code: 5003, StatusCode: http.StatusBadRequest, Err: "unsupported sort parameter %s", RuErr: "Неподдерживаемый параметр сортировки"}
	ErrURLAndTitleRequired  = DefinedError{Code: 5004, StatusCode: http.StatusBadRequest, Err: "URL and Title are required", RuErr: "Необходимо ввести URL и заголовок"}
	ErrIssueIDsRequired     = DefinedError{Code: 5005, StatusCode: http.StatusBadRequest, Err: "issue IDs are required", RuErr: "Необходимо ввести ID задачи"}
	ErrUnsupportedRole      = DefinedError{Code: 5006, StatusCode: http.StatusBadRequest, Err: "unsupported role %s", RuErr: "При добавлении пользователя в пространство указана некорректная роль (%s)"}
	ErrDeleteSuperUser      = DefinedError{Code: 5007, StatusCode: http.StatusBadRequest, Err: "you cannot delete superuser", RuErr: "У вас недостаточно прав на удаление суперпользователя"}
	ErrGeneric              = DefinedError{Code: 5000, StatusCode: http.StatusBadRequest, Err: "Something went wrong. Please try again later or contact the support team.", RuErr: "Что-то пошло не так. Повторите попытку позже или обратитесь в службу поддержки"}
	ErrInvalidDayFormat     = DefinedError{Code: 5008, StatusCode: http.StatusBadRequest, Err: "day must be in ddmmyyyy format", RuErr: "Необходимо указать дату в формате: ддммгггг"}
	ErrDemo                 = DefinedError{Code: 5009, StatusCode: http.StatusPaymentRequired, Err: "forbidden action in demo mode", RuErr: "Данное действие недоступно в демо-режиме"}
	ErrEntityToLarge        = DefinedError{Code: 5010, StatusCode: http.StatusRequestEntityTooLarge, Err: "size exceeds the allowed limit", RuErr: "Размер файла превышает допустимый."}
	ErrDuplicateEmail       = DefinedError{Code: 5011, StatusCode: http.StatusBadRequest, Err: "duplicated email", RuErr: "Пользователь с таким email уже добавлен"}
	ErrFileTooLarge         = DefinedError{Code: 5012, StatusCode: http.StatusRequestEntityTooLarge, Err: "uploaded file exceeds the 50MB size limit", RuErr: "Загруженный файл превышает допустимый размер 50 МБ"}
	ErrUpdateTooFrequent    = DefinedError{Code: 5013, StatusCode: http.StatusTooManyRequests, Err: "update too frequent, please wait", RuErr: "Слишком частые обновления, пожалуйста, подождите"}

	// 6*** - user errors
	ErrUserNotFound             = DefinedError{Code: 6001, StatusCode: http.StatusNotFound, Err: "user not found", RuErr: "Пользователь не найден"}
	ErrUsernameConflict         = DefinedError{Code: 6002, StatusCode: http.StatusConflict, Err: "username already exists", RuErr: "Пользователь с таким именем уже зарегистрирован в системе"}
	ErrNameRequired             = DefinedError{Code: 6003, StatusCode: http.StatusBadRequest, Err: "first_name and last_name are required", RuErr: "Поля имя и фамилия не могут быть пустыми"}
	ErrPasswordsNotEqual        = DefinedError{Code: 6004, StatusCode: http.StatusBadRequest, Err: "passwords do not match", RuErr: "Пароли не совпадают"}
	ErrInvalidResetToken        = DefinedError{Code: 6005, StatusCode: http.StatusNotFound, Err: "invalid reset token or user ID", RuErr: "Неверный токен сброса или ID пользователя"}
	ErrChangePasswordForbidden  = DefinedError{Code: 6006, StatusCode: http.StatusForbidden, Err: "only superuser can change password of another user", RuErr: "У вас недостаточно прав на смену пароля другого пользователя"}
	ErrNotOwnFilter             = DefinedError{Code: 6007, StatusCode: http.StatusForbidden, Err: "you do not own this filter", RuErr: "В вашем списке нет такого фильтра"}
	ErrCannotAddNonPublicFilter = DefinedError{Code: 6008, StatusCode: http.StatusForbidden, Err: "you cannot add a non-public filter", RuErr: "У вас недостаточно прав на сохранение приватного фильтра в свой список"}
	ErrCannotRemoveOwnFilter    = DefinedError{Code: 6009, StatusCode: http.StatusForbidden, Err: "you cannot remove your own filter", RuErr: "У вас недостаточно прав на удаление фильтра"}
	ErrBadNotifyIds             = DefinedError{Code: 6010, StatusCode: http.StatusBadRequest, Err: "bad ids request", RuErr: "Не верный список идентификаторов"}
	ErrUnsupportedAvatarType    = DefinedError{Code: 6011, StatusCode: http.StatusUnsupportedMediaType, Err: "unsupported avatar file type", RuErr: "Данный тип файла не поддерживается для установки аватара"}
	ErrFilterBadRequest         = DefinedError{Code: 6012, StatusCode: http.StatusBadRequest, Err: "incorrect format of transmitted data", RuErr: "Не верный формат переданных данных"}
	ErrBadTimezone              = DefinedError{Code: 6013, StatusCode: http.StatusBadRequest, Err: "wrong timezone ", RuErr: "Временная зона не поддерживается"}
	ErrEmailIsExist             = DefinedError{Code: 6014, StatusCode: http.StatusBadRequest, Err: "email is exist", RuErr: "Пользователь с таким Email уже существует"}
	ErrEmailChangeLimit         = DefinedError{Code: 6015, StatusCode: http.StatusTooManyRequests, Err: "the code was sent less than a minute ago", RuErr: "Запрос нового кода верификации можно делать раз в минуту"}
	ErrEmailVerify              = DefinedError{Code: 6016, StatusCode: http.StatusBadRequest, Err: "invalid or expired code", RuErr: "Неверный или просроченный код"}
	ErrSearchFilterNotFound     = DefinedError{Code: 6017, StatusCode: http.StatusNotFound, Err: "search filter not found", RuErr: "Фильтр не найден"}
	ErrResetPasswordForbidden   = DefinedError{Code: 6018, StatusCode: http.StatusForbidden, Err: "password reset forbidden in this environment", RuErr: "Сброс пароля недоступен в данном окружении"}
	ErrRewardBadRequest         = DefinedError{Code: 6019, StatusCode: http.StatusBadRequest, Err: "reward requires a title up to 100 characters and an emoji icon", RuErr: "Укажите название награды до 100 символов и значок-эмодзи"}
	ErrRewardNotFound           = DefinedError{Code: 6020, StatusCode: http.StatusNotFound, Err: "reward not found", RuErr: "Награда не найдена"}
	ErrWorkdayMinutes           = DefinedError{Code: 6021, StatusCode: http.StatusBadRequest, Err: "workday must be a whole number of minutes from 1 to 1440", RuErr: "Длина рабочего дня задаётся целым числом минут от 1 до 1440"}
	ErrWorkweekMinutes          = DefinedError{Code: 6022, StatusCode: http.StatusBadRequest, Err: "workweek must be a whole number of minutes: not less than the workday and not more than 10080", RuErr: "Длина рабочей недели задаётся целым числом минут: не меньше рабочего дня и не больше 10 080"}

	// 7*** - integration errors
	ErrInvalidEventType      = DefinedError{Code: 7001, StatusCode: http.StatusBadRequest, Err: "invalid event type", RuErr: "Указан неверный тип события"}
	ErrCannotEditIntegration = DefinedError{Code: 7002, StatusCode: http.StatusBadRequest, Err: "cannot edit integration", RuErr: "Невозможно редактировать интеграцию"}

	// 8*** - import errors
	ErrImportIDRequired       = DefinedError{Code: 8001, StatusCode: http.StatusBadRequest, Err: "importId must be specified", RuErr: "Необходимо указать ID импорта"}
	ErrJiraInvalidCredentials = DefinedError{Code: 8002, StatusCode: http.StatusBadRequest, Err: "jira invalid credentials", RuErr: "Ошибка аутентификации: проверьте логин, пароль или API-ключ для подключения к Jira"}

	// 9*** - admin errors
	ErrReleaseNoteNotFound   = DefinedError{Code: 9001, StatusCode: http.StatusNotFound, Err: "release note not found", RuErr: "Изменение версии не найдено"}
	ErrInvalidCronExpression = DefinedError{Code: 9002, StatusCode: http.StatusBadRequest, Err: "invalid cron expression", RuErr: "Неверное выражение для периодического задания"}
	ErrInvalidID             = DefinedError{Code: 9003, StatusCode: http.StatusBadRequest, Err: "invalid ID", RuErr: "Указан неверный ID"}
	ErrCronSettingNotFound   = DefinedError{Code: 9004, StatusCode: http.StatusNotFound, Err: "cron setting not found", RuErr: "Настройки периодического задания не найдены"}
	ErrReleaseNoteExists     = DefinedError{Code: 9005, StatusCode: http.StatusConflict, Err: "release note for this version already exists", RuErr: "Заметка к текущему релизу уже существует"}
	ErrTariffExist           = DefinedError{Code: 9006, StatusCode: http.StatusConflict, Err: "tariff for this user already exists", RuErr: "Данный пользователь уже тарифицируется"}
	ErrTariffNotFound        = DefinedError{Code: 9007, StatusCode: http.StatusNotFound, Err: "tariff not found", RuErr: "Тариф не найден"}
	ErrReleaseNoteEmptyBody  = DefinedError{Code: 9008, StatusCode: http.StatusBadRequest, Err: "the note content cannot be empty", RuErr: "Тело заметки к релизу не может быть пустым"}

	// 10*** - git errors
	ErrGitDisabled              = DefinedError{Code: 10001, StatusCode: http.StatusForbidden, Err: "git functionality is disabled", RuErr: "Функциональность Git отключена"}
	ErrGitRepositoryExists      = DefinedError{Code: 10002, StatusCode: http.StatusConflict, Err: "repository with this name already exists", RuErr: "Репозиторий с таким именем уже существует"}
	ErrGitInvalidRepositoryName = DefinedError{Code: 10003, StatusCode: http.StatusBadRequest, Err: "invalid repository name: only alphanumeric characters, hyphens, underscores and dots are allowed", RuErr: "Некорректное имя репозитория: допустимы только буквы, цифры, дефисы, подчеркивания и точки"}
	ErrGitRepositoryNotFound    = DefinedError{Code: 10004, StatusCode: http.StatusNotFound, Err: "git repository not found", RuErr: "Git репозиторий не найден"}
	ErrGitCommandFailed         = DefinedError{Code: 10005, StatusCode: http.StatusInternalServerError, Err: "git command failed: %s", RuErr: "Не удалось выполнить git команду: %s"}
	ErrGitInvalidBranch         = DefinedError{Code: 10006, StatusCode: http.StatusBadRequest, Err: "invalid branch name", RuErr: "Некорректное имя ветки"}
	ErrGitPathCreationFailed    = DefinedError{Code: 10007, StatusCode: http.StatusInternalServerError, Err: "failed to create repository directory", RuErr: "Не удалось создать директорию для репозитория"}

	// 11*** - SSH errors
	ErrSSHKeyInvalidData    = DefinedError{Code: 11001, StatusCode: http.StatusBadRequest, Err: "invalid SSH key data", RuErr: "Некорректные данные SSH ключа"}
	ErrSSHKeyAlreadyExists  = DefinedError{Code: 11002, StatusCode: http.StatusConflict, Err: "SSH key with this fingerprint already exists", RuErr: "SSH ключ с таким отпечатком уже существует"}
	ErrSSHKeyNotFound       = DefinedError{Code: 11003, StatusCode: http.StatusNotFound, Err: "SSH key not found", RuErr: "SSH ключ не найден"}
	ErrSSHInvalidPublicKey  = DefinedError{Code: 11004, StatusCode: http.StatusBadRequest, Err: "invalid SSH public key format", RuErr: "Неверный формат SSH публичного ключа"}
	ErrSSHAccessDenied      = DefinedError{Code: 11005, StatusCode: http.StatusForbidden, Err: "SSH access denied", RuErr: "SSH доступ запрещен"}
	ErrSSHDisabled          = DefinedError{Code: 11006, StatusCode: http.StatusForbidden, Err: "SSH access is disabled", RuErr: "SSH доступ отключен"}
	ErrSSHRateLimitExceeded = DefinedError{Code: 11007, StatusCode: http.StatusTooManyRequests, Err: "SSH rate limit exceeded", RuErr: "Превышен лимит SSH запросов"}
)

var ErrFormAnswerDependOn = errors.New("depend_on field has invalid value")
