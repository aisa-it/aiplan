# Design

## Context

- Флаги поведения проекта уже живут столбцами `dao.Project` с `gorm:"default:…"`
  (`IssueDeletionAllowed`, `MemberAttachmentsAllowed`, `AdminRulesEnforced`), попадают в
  `dto.ProjectLight` через `ToLightDTO` и правятся `PATCH` проекта, если поле есть в
  `allowedFields` (`pkg/server/http-project.go`). Колонки добавляет AutoMigrate. Изменения
  этих флагов в историю проекта не пишутся — `ProjectSnapshot` их не содержит.
- Ручки записей работ регистрируются через `s.issueRoute(...)` (`pkg/server/http-issue.go`),
  который ставит `IssuePermissionMiddleware` и принимает дополнительные роутовые middleware.
  Порядок исполнения: группа → `IssuePermissionMiddleware` → переданные middleware → ручка.
- Оценку принимают четыре места: `updateIssue` (`data["estimate_time"]`,
  `pkg/server/http-issue.go`), `createIssue` (`issue.EstimateTime`,
  `pkg/server/http-project.go`), MCP `create_issue` и `update_issue`
  (`pkg/mcp/tools/issues.go`). В MCP-правке проект задачи уже подтянут `Joins("Project")`,
  в MCP-создании проект загружен в переменную `project`.
- Фронт читает флаги проекта задачи из `issueData.project_detail` (так сделаны
  `member_attachments_allowed` в `IssuePanel`/`IssuePreview` и `issue_deletion_allowed` в
  `SingleIssueButtons` с запасным `projectStore.project`). Панель `WorklogPanel` стоит в
  `SingleIssueDrawer.vue`, вкладка «Журнал работ» — в `SingleIssueActivity.vue`
  (`tab = ref('comments')`, панели под `keep-alive`, выбранная вкладка не запоминается).

## Goals / Non-Goals

**Goals:**

- Один флаг проекта, одна проверка на бэке для всех четырёх ручек записей работ.
- Оценка глушится во всех точках входа (REST и MCP), а не только там, куда ходит фронт.

**Non-Goals:**

- Не скрываем числа времени из ответов о задаче, не отключаем AQL-поля
  `estimate`/`worklog*` и сортировку по ним.
- Не фильтруем ленту активности: события о записях работ при выключенном учёте остаются в
  БД, а вкладка, которая их показывает, просто скрыта.
- Не пишем изменение флага в историю проекта (как и у прочих флагов).
- Не трогаем копирование/перенос задач: перенос штатно переносит записи, копия штатно
  копирует оценку, независимо от флага целевого проекта.

## Decisions

### Флаг — столбец `time_tracking_enabled` у `dao.Project`, `default:false`

Так же, как `admin_rules_enforced`: поле в `dao.Project`, в `dto.ProjectLight`, в
`ToLightDTO` обоих вариантов (`Project` и `ProjectWithCount`), в `allowedFields`.
AutoMigrate добавит колонку с `DEFAULT false`, существующие строки получат `false` без
отдельной миграции.

Альтернатива — ключ в `hide_fields` (jsonb). Отвергнута: `hide_fields` — про видимость
полей в интерфейсе, а здесь меняется и поведение API; булев столбец читается и в SQL, и в
коде без разбора JSON.

### Проверка записей работ — роутовый middleware, а не код в каждой ручке

`timeTrackingMiddleware` передаётся последним аргументом в четыре вызова `s.issueRoute`
для `/worklogs/`. Он берёт `apicontext.GetContext(c).GetProject()` и при
`!project.TimeTrackingEnabled` возвращает `EErrorDefined(c, apierrors.ErrTimeTrackingDisabled)`.
Стоит после `IssuePermissionMiddleware`, поэтому отказ по правам проверяется раньше — это
требование спеки («тот, кому запрещено, получает прежнюю ошибку прав»).

Почему не через движок (`engine.Authorizer`): выключенная функция — не право, и ответ
должен нести свой код, а не общий `Forbidden`. Тест `TestNoHandmadePermissionChecks`
ловит сравнения роли/авторства, проверка флага проекта под него не попадает.

Почему не в каждой ручке: четыре одинаковых `if` — место, где пятая ручка (например,
будущая сумма по пользователю) забудет проверку.

### Новая ошибка `ErrTimeTrackingDisabled`, код 4706, HTTP 403

Следующий свободный код семейства записей работ (4701–4705). 403, а не 404: ресурс есть,
но функция в проекте запрещена; фронтовый перехватчик на 404 с кодами из
`NOT_FOUND_ERROR_CODES` уводит на `/not-found`, на 403 — нет. Код в
`NOT_FOUND_ERROR_CODES` не добавлять. Фронт при выключенном учёте в эти ручки не ходит,
так что ошибка видна только API-клиентам.

### Оценка: тихо выкидываем поле до валидации

- `updateIssue`: если учёт выключен, `delete(data, "estimate_time")` до блока разбора
  оценки — значит, нет ни ошибки на недопустимое значение, ни события в истории, ни
  попадания в `Select` апдейта.
- `createIssue` (REST): `issue.EstimateTime = nil` до проверки `ValidIssueEstimateTime`.
- MCP `update_issue`: при `!issue.Project.TimeTrackingEnabled` пропускаем ветку
  `args["estimate_time"]`. MCP `create_issue`: то же по `project.TimeTrackingEnabled`.

Тихое игнорирование, а не ошибка — выбор пользователя; совпадает с уже существующим
поведением «участник не автор и не исполнитель передал оценку — запрос проходит, оценка
не меняется».

### Фронт: видимость по проекту задачи

- `interfaces/projects.ts`: `time_tracking_enabled?: boolean`.
- `GeneralProjectSettings.vue`: переключатель «Учёт времени» последним блоком перед
  кнопками, поле в начальном снимке формы и в теле сохранения — по образцу
  `admin_rules_enforced`.
- `SingleIssueDrawer.vue`: `v-if` на `WorklogPanel` и на разделитель над ним.
- `SingleIssueActivity.vue`: `v-if` на `q-tab name="worklog"` и на `q-tab-panel`;
  `watch` на флаг: если он стал ложным при `tab === 'worklog'`, ставим `'comments'`.
- Флаг — один computed `isTimeTrackingEnabled`: `(issueData.project_detail ??
  projectStore.project)?.time_tracking_enabled === true`. Строгое `=== true`: старый ответ
  без поля трактуется как «выключено», что совпадает с дефолтом бэка.

Отдельный composable не заводим: потребителей два, оба читают один и тот же стор.

## Risks / Trade-offs

- [Во всех проектах, где учётом уже пользовались, после выката панель пропадёт] → фича не
  выпущена (ветка `tempo`); при выкате на стенд, где уже есть записи, администраторам
  нужно включить настройку. Автовключение по наличию записей не делаем — оно бы
  противоречило «по умолчанию выключено» и разошлось бы между стендами.
- [Флаг выключили, пока у пользователя открыта задача] → фронт узнает об этом при
  следующей загрузке задачи; ручки записей до этого ответят 4706, перехватчик покажет
  текст ошибки. Приемлемо.
- [Middleware использует ленивый `GetProject()`] → лишнего запроса нет, если проект уже
  загружен `IssuePermissionMiddleware`; в худшем случае — один лёгкий запрос по PK.
- [Эталоны прав `authz_matrix.golden`/`authz_scopes.golden`] → решения Authorizer не
  меняются, роутовый middleware в матрицу не входит; после правок прогнать
  `go test ./pkg/server/ -run 'TestAuthz|Permissions'` и убедиться, что diff эталонов пуст.

## Migration Plan

Миграция — AutoMigrate новой колонки с `DEFAULT false`. Откат: старая версия кода колонку
не читает и не мешает ей; удалять колонку при откате не требуется.
