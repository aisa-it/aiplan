# Tasks

> Новые тесты не пишутся (правило проекта). Проверка каждого Go-шага: `go fmt` → `golangci-lint` → `go build` (бинарник после сборки удалить). Эталон прав обновляется осознанно, с просмотром diff.

## 1. Модель и валидация (`pkg/dao`, `pkg/apierrors`)

- [x] 1.1 Добавить `dao.WorkspaceDocPropertyTemplate` и `dao.DocProperty` (новый файл `pkg/dao/doc_property.go`), `TableName`, `ToDTO`; зарегистрировать в `dao.Models()`; DTO в `pkg/dto`. Проверка: сборка проходит, при старте с миграцией в локальной БД появились обе таблицы и уникальный индекс `doc_id + template_id`
- [x] 1.2 Уникальность названия шаблона без учёта регистра в пространстве (индекс по `workspace_id, lower(name)` — тегом или ручной миграцией). Проверка: `\d workspace_doc_property_templates` в psql показывает индекс
- [x] 1.3 Новые ошибки в `apierrors` (недопустимый тип поля документа, дубль названия 409, смена типа 400) на свободных кодах 45xx. Проверка: сборка, коды не пересекаются (`grep` по коду)
- [x] 1.4 Функция подготовки значения поля документа: тип ∈ `string|number|boolean`, строка ≤ 1000 рун, `null`/`""` → сброс, `number` → каноническая запись; поверх `types.ValidatePropertyValue`/`NormalizeNumberValue`/`SerializePropertyValue`. Проверка: lint + build
- [x] 1.5 Общая функция сборки полей документа (шаблоны пространства по `sort_order, created_at` ⨝ значения ⨝ дефолты через `DefaultPropertyValue`/`ParsePropertyValue`). Проверка: lint + build
- [x] 1.6 Удаление значений в `(*Doc).BeforeDelete` и при удалении пространства (найти точку удаления пространства). Проверка: на локальной БД удаление документа с заполненным полем убирает его строки из `doc_properties`

## 2. Права (`pkg/engine`)

- [x] 2.1 Действия `ActionWorkspaceDocPropertyManage` (`workspace.doc_property.manage`) и `ActionDocPropertySet` (`doc.property.set`) в `pkg/engine/action.go`; первое — в `workspaceAdminOrOwner`, второе — в `docEdit` (`authz-areas.go`). Проверка: `go test ./pkg/engine/...` и `go test ./pkg/server/ -run 'TestAuthz|Permissions'` зелёные

## 3. Активность (`pkg/activity-tracker`, `pkg/types/activities`)

- [x] 3.1 Поле активности `doc_property` и метод трекера записи изменения значения (`LayerDoc`, `DocID`, `WorkspaceID`, `Old/NewIdentifier = template_id`, `Old/NewValue`), не пишет при равенстве значений. Проверка: lint + build
- [x] 3.2 Убедиться, что email-конвейер документа (`pkg/notifications/email/layer-doc.go`) пропускает `doc_property`, не роняя дайджест; при необходимости — явный пропуск. Проверка: чтение кода конвейера + на стенде смена поля в отслеживаемом документе не даёт ошибок в логе при обработке уведомлений

## 4. REST (`pkg/server`)

- [x] 4.1 Общая функция установки значения (шаблон этого пространства → 404, подготовка значения, upsert/удаление в транзакции, событие активности из 3.1) — для REST и MCP. Проверка: lint + build
- [x] 4.2 Ручки шаблонов `GET|POST /doc-property-templates/`, `PATCH|DELETE /doc-property-templates/:templateId/` через `s.workspaceRoute` (`ActionWorkspaceView` / `ActionWorkspaceDocPropertyManage`) с swagger-комментариями. Проверка: на локальном стенде админ создаёт/переименовывает/удаляет шаблон; участник (роль 10) получает 403; дубль названия — 409; PATCH с `type` — 400
- [x] 4.3 Ручки значений `GET /doc/:docId/properties/` (`ActionDocView`) и `POST /doc/:docId/properties/:templateId/` (`ActionDocPropertySet`) через `s.docRoute` в `AddDocServices`. Проверка на стенде: персональный редактор заполняет поле; читатель получает 403 на POST и 200 на GET; `"abc"` в `number` — 400; `"1.50"` отдаётся `1.5`; в `GET .../activities/` появилась запись
- [x] 4.4 Обновить эталон `go test ./pkg/server/ -run TestAuthz -update`, просмотреть diff `authz_scopes.golden`: новые строки повторяют решения соседних роутов пространства/документа. Проверка: повторный прогон без `-update` зелёный

## 5. MCP (`pkg/mcp/tools/docs.go`)

- [x] 5.1 Инструменты `get_doc_properties(doc_id)` и `set_doc_property(doc_id, template_id, value)` под `DocPermissionsMiddleware`, установка — с `policy.Authorize(ActionDocPropertySet)`, логика — общие функции из 1.5 и 4.1. Проверка: на локальном стенде с `MCP_ENABLED=true` чтение и установка работают, без права правки — ошибка прав

## 6. Фронт (`aiplan-front`)

- [x] 6.1 API-слой: `services` для шаблонов и значений через `api.request` с локальными типами. Проверка: `tsc --noEmit` — счётчик ошибок не вырос относительно базового
- [x] 6.2 Вкладка «Поля документов» в `modules/workspace-settings` (видна админу/владельцу): список, создание (название + тип), переименование, порядок, удаление с подтверждением. Проверка: сборка `nvm use 22 && yarn build`, на стенде подменой статики — CRUD работает, участнику вкладка не показывается
- [x] 6.3 Блок полей на странице документа (`pages/AiDocPage.vue` + компонент в `components/aidoc`): инпут / числовой инпут / переключатель, редактирование по праву правки документа, иначе только просмотр. Проверка: на стенде редактор меняет поля, читатель видит значения без возможности правки
- [x] 6.4 Рендер события `doc_property` в активности документа («Поле «X»: было → стало», для удалённого шаблона — «Удалённое поле»). Проверка: на стенде запись видна во вкладке активности, после удаления шаблона — с пометкой
- [x] 6.5 `prettier` по изменённым файлам, удалить `dist` после проверки. Проверка: `prettier --check` по изменённым файлам чистый

## 7. Документация

- [x] 7.1 Раздел «Кастомные поля АИДока» в `CLAUDE.md`: таблицы, действия движка, ручки, решение про название поля в активности и `boolean false` = пусто. Проверка: раздел есть и совпадает с реализованным
- [x] 7.2 Пользовательская справка в `aiplan-help` (настройка полей пространства, заполнение в документе). Проверка: страница справки описывает оба сценария

## Workflow follow-up

- Архивировать change после ревью и выката.
