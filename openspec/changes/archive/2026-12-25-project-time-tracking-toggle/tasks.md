# Tasks

Новые тесты не пишутся без отдельной просьбы: проверка — сборка, встроенный PostgreSQL,
наблюдаемое поведение. Проверка Go-кода в группах 1–3: `go fmt` → `golangci-lint` →
`go build`, собранный бинарник удалить. Ручки через HTTP не проверяются.

Порядок: группы 1–3 — бэкенд, группа 4 — интерфейс, группа 5 — сквозная проверка.
Интерфейс проверяется headless-хромом против локально поднятого сервера с правками бэка.

## 1. Бэкенд: флаг проекта

- [x] 1.1 Добавить в `dao.Project` поле `TimeTrackingEnabled bool` (`json:"time_tracking_enabled" gorm:"default:false"`) с однострочным комментарием по образцу соседних флагов; проверка — после старта на встроенном PostgreSQL у `projects` есть колонка `time_tracking_enabled` с `DEFAULT false`, у строк, созданных до старта, значение `false`, второй старт подряд проходит без ошибок
- [x] 1.2 Добавить `TimeTrackingEnabled` в `dto.ProjectLight` и заполнять его в `(*Project).ToLightDTO()` и `(*ProjectWithCount).ToLightDTO()`; проверка — `go build ./...`, в JSON от обоих `ToLightDTO()` есть `time_tracking_enabled`
- [x] 1.3 Добавить `"time_tracking_enabled"` в `allowedFields` (`pkg/server/http-project.go`); проверка — на встроенном PostgreSQL `updateProject` с полем меняет колонку, без поля не трогает

## 2. Бэкенд: записи работ при выключенном учёте

- [x] 2.1 Добавить в `pkg/apierrors` `ErrTimeTrackingDisabled` (код 4706, 403, тексты «time tracking is disabled in this project» / «Учёт времени в проекте выключен»); не добавлять код в `NOT_FOUND_ERROR_CODES` фронта; проверка — `go build ./...`, код 4706 в файле встречается один раз
- [x] 2.2 Добавить роутовый middleware `timeTrackingMiddleware` (по `apicontext.GetContext(c).GetProject()`, с проверкой `apiContext.Error()`) и передать его последним аргументом в четыре вызова `s.issueRoute` для `/worklogs/` в `pkg/server/http-issue.go`; проверка — `go build ./...`, сервер поднимается (boot-check `checkRouteActions` не падает)
- [x] 2.3 Дописать в swagger-аннотации четырёх ручек `pkg/server/http-worklogs.go` строку `@Failure 403` про выключенный учёт (пересборка `server/docs` и `aiplan-api-ts` — отдельной командой); проверка — `go fmt` без изменений в аннотациях, `go build` проходит
- [x] 2.4 Прогнать `go test ./pkg/server/ -run 'TestAuthz|Permissions|TestNoHandmade'`; проверка — тесты зелёные, `git --no-optional-locks status` не показывает изменений в `pkg/server/testdata/*.golden`

## 3. Бэкенд: оценка при выключенном учёте

- [x] 3.1 В `updateIssue` (`pkg/server/http-issue.go`) при выключенном учёте проекта удалять `estimate_time` из `data` до блока разбора оценки; проверка — на встроенном PostgreSQL правка задачи проекта без учёта с оценкой 120 и новым названием меняет только название, правка с оценкой −5 проходит без ошибки, событий `estimate_time` в `activity_events` не появляется
- [x] 3.2 В `createIssue` (`pkg/server/http-project.go`) при выключенном учёте обнулять `issue.EstimateTime` до проверки `ValidIssueEstimateTime`; проверка — на встроенном PostgreSQL задача проекта без учёта, созданная с оценкой 480, сохраняется с `estimate_time IS NULL`
- [x] 3.3 В MCP `create_issue` и `update_issue` (`pkg/mcp/tools/issues.go`) пропускать разбор `estimate_time`, когда у проекта задачи учёт выключен; проверка — `go build ./...`, вызов обработчика с проектом без учёта и `estimate_time: 120` не меняет оценку и не возвращает ошибку
- [x] 3.4 Проверить включённый учёт на тех же путях; проверка — на встроенном PostgreSQL в проекте с `time_tracking_enabled = true` оценка ставится, −5 отклоняется ошибкой 4029, как до правок; `go fmt` → `golangci-lint` → `go build`, бинарник удалён

## 4. Интерфейс

- [x] 4.1 Добавить `time_tracking_enabled?: boolean` в тип проекта (`interfaces/projects.ts`); проверка — `tsc --noEmit` не даёт новых ошибок относительно базового счётчика
- [x] 4.2 Добавить в `GeneralProjectSettings.vue` переключатель «Учёт времени» с пояснением «В задачах проекта появятся панель учёта времени и вкладка „Журнал работ“» по образцу `admin_rules_enforced`: в разметке, в начальном снимке формы и в теле сохранения; проверка — в headless Chromium против локально поднятого сервера с правками групп 1–3 (на стенде поля ещё нет, подмена статики не годится) переключатель виден, включение активирует кнопку сохранения, после сохранения `PATCH` уходит с `time_tracking_enabled: true`
- [x] 4.3 В `SingleIssueDrawer.vue` завести computed `isTimeTrackingEnabled` (`(issueData.project_detail ?? project)?.time_tracking_enabled === true`) и повесить `v-if` на `WorklogPanel` и разделитель над ним; проверка — в headless Chromium у задачи проекта без учёта панели нет и нет двойного разделителя, у задачи проекта с учётом — панель на месте
- [x] 4.4 В `SingleIssueActivity.vue` тем же правилом скрыть `q-tab name="worklog"` и его `q-tab-panel`, а при переходе флага в ложь с открытой вкладкой `worklog` ставить `tab = 'comments'`; проверка — в headless Chromium вкладок три у задачи без учёта, четыре у задачи с учётом; открыть «Журнал работ», перейти по ссылке к задаче проекта без учёта — активна «Комментарии»
- [x] 4.5 Проверить превью задачи чужого проекта: из поиска по пространству открыть превью задачи проекта без учёта, находясь в проекте с учётом; проверка — в headless Chromium панели и вкладки журнала нет; сборка `source ~/.nvm/nvm.sh && nvm use 22 && yarn build` проходит, `prettier --check` по изменённым файлам чист, `dist` удалён

## 5. Сквозная проверка и документация

- [x] 5.1 На локально поднятом сервере (не на проде `aiplan.aisa.ru`) пройти сценарий: включить учёт в проекте → списать время и поставить оценку → выключить → убедиться, что панели и вкладки нет → включить → оценка, затрачено и записи на месте; проверка — скриншоты на каждом шаге, числа совпадают
- [x] 5.2 Внести в раздел «Учёт времени» `CLAUDE.md` решения: флаг `time_tracking_enabled` (default false, без автовключения), роутовый middleware на `/worklogs/` после прав, код 4706/403 и почему не 404, тихое игнорирование оценки в REST и MCP, видимость на фронте по `project_detail` задачи; проверка — раздел есть в `CLAUDE.md`, в коде нет комментариев с номерами задач и внутренней кухней

## Workflow follow-up

- Перегенерировать swagger (`pkg/server/docs`) и `aiplan-api-ts`, когда будет `swag`.
- Архивировать change после ревью.
