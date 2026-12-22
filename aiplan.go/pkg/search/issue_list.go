package search

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/cache"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/types"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/gofrs/uuid"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Visibility — что поиску нужно от политики видимости движка: задачи и
// шаблоны кастомных полей в них. Реализуется *policy.Enforcer и движком ядра.
type Visibility interface {
	VisibleProjects(ctx context.Context, req engine.IssueScope, db *gorm.DB) *gorm.DB
	ScopeIssues(ctx context.Context, req engine.IssueScope, q *gorm.DB) *gorm.DB
	ScopePropertyTemplates(ctx context.Context, s engine.Subject, q *gorm.DB) *gorm.DB
}

// Searcher выполняет поиск задач. Ручка поиска доступна любому участнику,
// и разграничение держится только на условиях запроса, поэтому политика
// видимости обязательна и подставляется явно.
type Searcher struct {
	visibility Visibility
}

// New создаёт поиск с политикой видимости. nil недопустим: поиск без
// ограничения видимости отдаёт чужие задачи.
func New(visibility Visibility) *Searcher {
	if visibility == nil {
		panic("search: visibility policy is required")
	}
	return &Searcher{visibility: visibility}
}

// resolveScope загружает сущности субъекта, нужные режиму, и отказывает
// до похода в БД: без пользователя или при ошибке загрузки запрос не
// выполняется вовсе. Вызывается до параллельных запросов: ленивые геттеры
// не потокобезопасны, а после загрузки отдают кеш.
func resolveScope(scope engine.IssueScope) error {
	if scope.Subject == nil || scope.Subject.User() == nil {
		return apierrors.ErrIssueForbidden
	}
	scopeSprint(scope)
	scopeProjectID(scope)
	return scope.Subject.Err()
}

// scopeIssues навешивает ограничение видимости. Страховка построителя:
// публичные методы отказывают раньше через resolveScope, но сам запрос без
// ограничения существовать не должен — тогда он пустой, а не полный.
func (s *Searcher) scopeIssues(ctx context.Context, scope engine.IssueScope, q *gorm.DB) *gorm.DB {
	if scope.Subject == nil || scope.Subject.User() == nil {
		return q.Where("1 = 0")
	}
	q = s.visibility.ScopeIssues(ctx, scope, q)
	if scope.Subject.Err() != nil {
		return q.Where("1 = 0")
	}
	return q
}

// propertyTemplateScope — ограничение видимости шаблонов полей для субъекта
// запроса в виде gorm-scope для dao.FillIssuesProperties.
func (s *Searcher) propertyTemplateScope(ctx context.Context, scope engine.IssueScope) dao.PropertyTemplateScope {
	return func(q *gorm.DB) *gorm.DB {
		return s.visibility.ScopePropertyTemplates(ctx, scope.Subject, q)
	}
}

// scopeSprint — спринт запроса в режиме ScopeSprint, иначе nil.
func scopeSprint(scope engine.IssueScope) *dao.Sprint {
	if scope.Kind != engine.ScopeSprint {
		return nil
	}
	return scope.Subject.Sprint()
}

// scopeProjectID — проект запроса в режиме ScopeProject, иначе uuid.Nil.
func scopeProjectID(scope engine.IssueScope) uuid.UUID {
	if scope.Kind != engine.ScopeProject {
		return uuid.Nil
	}
	if pm := scope.Subject.ProjectMember(); pm != nil {
		return pm.ProjectId
	}
	return uuid.Nil
}

func (s *Searcher) buildSearchQuery(ctx context.Context, db *gorm.DB, scope engine.IssueScope) *gorm.DB {
	searchParams := scope.Params
	user := scope.Subject.User()
	if user == nil {
		user = &dao.User{}
	}
	sprint := scopeSprint(scope)
	globalSearch := scope.Kind != engine.ScopeProject
	searchParams.OrderByParam = strings.TrimPrefix(searchParams.OrderByParam, "-")

	var query *gorm.DB
	if searchParams.LightSearch {
		query = db.
			Preload("State").
			Preload("Project").
			Preload("Workspace").
			Preload("Assignees").
			Preload("Watchers").
			Preload("Labels")
	} else {
		query = db.
			Preload("Workspace").
			Preload("State").
			Preload("Project").
			Preload("Assignees").
			Preload("Watchers").
			Preload("Labels").
			Preload("Sprints").
			Preload("IssueType").
			Preload("Parent.State")
	}

	// Add membership info to project details on global search
	if globalSearch && !searchParams.LightSearch {
		query = query.Set("userId", user.ID)
	}

	// Видимость задач решает движок
	query = s.scopeIssues(ctx, scope, query)

	// Filter only sprint issues
	if sprint != nil {
		issuesID := make([]uuid.UUID, len(sprint.Issues))
		for i, issue := range sprint.Issues {
			issuesID[i] = issue.ID
		}
		query = query.Where("issues.id in (?)", issuesID)
	}

	// Filters
	{
		if len(searchParams.Filters.AuthorIds) > 0 {
			query = query.Where("issues.created_by_id in (?)", searchParams.Filters.AuthorIds)
		}

		if !searchParams.Filters.AssigneeIds.IsEmpty() {
			q := db.Where("issues.id in (?)",
				db.Select("issue_id").
					Where("assignee_id in (?)", searchParams.Filters.AssigneeIds.Array).
					Model(&dao.IssueAssignee{}))
			if searchParams.Filters.AssigneeIds.IncludeEmpty {
				q = q.Or("issues.id not in (?)", db.
					Select("issue_id").
					Model(&dao.IssueAssignee{}))
			}
			query = query.Where(q)
		}

		if !searchParams.Filters.WatcherIds.IsEmpty() {
			q := db.Where("issues.id in (?)",
				db.Select("issue_id").
					Where("watcher_id in (?)", searchParams.Filters.WatcherIds.Array).
					Model(&dao.IssueWatcher{}))
			if searchParams.Filters.WatcherIds.IncludeEmpty {
				q = q.Or("issues.id not in (?)", db.
					Select("issue_id").
					Model(&dao.IssueWatcher{}))
			}
			query = query.Where(q)
		}

		if len(searchParams.Filters.Priorities) > 0 {
			hasNull := false
			var arr []any
			for _, p := range searchParams.Filters.Priorities {
				if p != "" {
					arr = append(arr, p)
				} else {
					hasNull = true
				}
			}
			if hasNull {
				query = query.Where("issues.priority in (?) or issues.priority is null", arr)
			} else {
				query = query.Where("issues.priority in (?)", arr)
			}
		}

		if !searchParams.Filters.Labels.IsEmpty() {
			q := db.Where("issues.id in (?)", db.
				Model(&dao.IssueLabel{}).
				Select("issue_id").
				Where("label_id in (?)", searchParams.Filters.Labels.Array))
			if searchParams.Filters.Labels.IncludeEmpty {
				q = q.Or("issues.id not in (?)", db.
					Select("issue_id").
					Model(&dao.IssueLabel{}))
			}
			query = query.Where(q)
		}

		if !searchParams.Filters.IssueTypes.IsEmpty() {
			q := db.Where("issues.issue_type_id in (?)", searchParams.Filters.IssueTypes.Array)
			if searchParams.Filters.IssueTypes.IncludeEmpty {
				q = q.Or("issues.issue_type_id is null")
			}
			query = query.Where(q)
		}

		if len(searchParams.Filters.SprintIds) > 0 {
			q := db.Where("issues.id in (?)", db.
				Model(&dao.SprintIssue{}).
				Select("issue_id").
				Where("sprint_id in (?)", searchParams.Filters.SprintIds))
			if slices.Contains(searchParams.Filters.SprintIds, "") {
				q = q.Or("issues.id not in (?)", db.
					Select("issue_id").
					Model(&dao.SprintIssue{}))
			}
			query = query.Where(q)
		}

		if len(searchParams.Filters.WorkspaceIds) > 0 {
			query = query.Where("issues.workspace_id in (?)",
				db.Select("workspace_id").
					Model(&dao.WorkspaceMember{}).
					Where("member_id = ?", user.ID).
					Where("workspace_id in (?)", searchParams.Filters.WorkspaceIds))
		}

		if len(searchParams.Filters.WorkspaceSlugs) > 0 {
			query = query.Where("issues.workspace_id in (?)",
				db.Model(&dao.WorkspaceMember{}).
					Select("workspace_id").
					Where("member_id = ?", user.ID).
					Where("workspace_id in (?)", db.Model(&dao.Workspace{}).
						Select("id").
						Where("slug in (?)", searchParams.Filters.WorkspaceSlugs)))
		}

		if len(searchParams.Filters.ProjectIds) > 0 {
			query = query.Where("issues.project_id in (?)",
				db.Select("project_id").
					Model(&dao.WorkspaceMember{}).
					Where("member_id = ?", user.ID).
					Where("project_id in (?)", searchParams.Filters.ProjectIds))
		}

		// If workspace not specified, use all user workspaces
		if len(searchParams.Filters.WorkspaceIds) == 0 && len(searchParams.Filters.WorkspaceSlugs) == 0 && globalSearch && !user.IsSuperuser {
			query = query.Where("issues.workspace_id in (?)",
				db.Select("workspace_id").
					Model(&dao.WorkspaceMember{}).
					Where("member_id = ?", user.ID))
		}

		if searchParams.Filters.AssignedToMe {
			query = query.Where("issues.id in (?)", db.Select("issue_id").Model(&dao.IssueAssignee{}).Where("assignee_id = ?", user.ID))
		}

		if searchParams.Filters.WatchedByMe {
			query = query.Where("issues.id in (?)", db.Select("issue_id").Model(&dao.IssueWatcher{}).Where("watcher_id = ?", user.ID))
		}

		if searchParams.Filters.AuthoredByMe {
			query = query.Where("issues.created_by_id = ?", user.ID)
		}

		if searchParams.OnlyActive || len(searchParams.Filters.StateIds) > 0 {
			subQuery := db.Model(&dao.State{}).
				Select("id")

			if searchParams.OnlyActive {
				subQuery = subQuery.
					Where("\"group\" <> ?", "cancelled").
					Where("\"group\" <> ?", "completed")
			}

			if len(searchParams.Filters.StateIds) > 0 {
				subQuery = subQuery.
					Where("issues.state_id in (?)", searchParams.Filters.StateIds)
			}

			query = query.Where("issues.state_id in (?)", subQuery)
		}

		if searchParams.OnlyPinned {
			query = query.Where("issues.pinned = true")
		}

		if searchParams.Filters.SearchQuery != "" {
			query = query.Joins("join projects p on p.id = issues.project_id").
				Where("p.deleted_at IS NULL").
				Where(dao.Issue{}.FullTextSearch(db, searchParams.Filters.SearchQuery))
		}

		query = searchParams.Filters.CreatedAtFrom.FilterQuery(query, "issues.created_at", true)
		query = searchParams.Filters.CreatedAtTo.FilterQuery(query, "issues.created_at", false)

		query = searchParams.Filters.UpdatedAtFrom.FilterQuery(query, "issues.updated_at", true)
		query = searchParams.Filters.UpdatedAtTo.FilterQuery(query, "issues.updated_at", false)

		query = searchParams.Filters.StartDateFrom.FilterQuery(query, "issues.start_date", true)
		query = searchParams.Filters.StartDateTo.FilterQuery(query, "issues.start_date", false)

		query = searchParams.Filters.TargetDateFrom.FilterQuery(query, "issues.target_date", true)
		query = searchParams.Filters.TargetDateTo.FilterQuery(query, "issues.target_date", false)

		query = searchParams.Filters.CompletedAtFrom.FilterQuery(query, "issues.completed_at", true)
		query = searchParams.Filters.CompletedAtTo.FilterQuery(query, "issues.completed_at", false)
	}

	// Ignore slave issues
	if searchParams.HideSubIssues {
		query = query.Where("issues.parent_id is null")
	}

	// Ignore draft issues
	if !searchParams.Draft {
		query = query.Where("issues.draft = false or issues.draft is null")
	}

	if searchParams.OnlyCount {
		return query.Model(&dao.Issue{})
	}

	var selectExprs []string
	var selectInterface []any

	// Fetch counters fo full search
	if !searchParams.LightSearch {
		selectExprs = []string{
			"issues.*",
		}
		selectInterface = []any{}
	} else {
		selectExprs = []string{
			"issues.*",
		}
	}

	// Rank count
	if searchParams.Filters.SearchQuery != "" {
		searchSelects := []string{
			"ts_headline('russian', issues.name, websearch_to_tsquery('russian', ?)) as name_highlighted",
			"ts_headline('russian', issues.description_stripped, websearch_to_tsquery('russian', ?), 'MaxFragments=10, MaxWords=8, MinWords=3') as desc_highlighted",
			"calc_rank(tokens, p.identifier, issues.sequence_id, ?) as ts_rank",
		}
		searchInterface := []any{
			searchParams.Filters.SearchQuery,
			searchParams.Filters.SearchQuery,
			searchParams.Filters.SearchQuery,
		}

		selectExprs = append(selectExprs, searchSelects...)
		selectInterface = append(selectInterface, searchInterface...)
	}

	order := &clause.OrderByColumn{Desc: searchParams.Desc}
	switch searchParams.OrderByParam {
	case "priority":
		order = nil
		sql := "case when priority='urgent' then 5 when priority='high' then 4 when priority='medium' then 3 when priority='low' then 2 when priority is null then 1 end"
		if searchParams.Desc {
			sql += " DESC"
		}
		query = query.Order(sql)
	case "author":
		selectExprs = append(selectExprs, "(?) as author_sort")
		selectInterface = append(selectInterface, db.Select("COALESCE(NULLIF(last_name,''), email)").Where("id = issues.created_by_id").Model(&dao.User{}))
		order.Column = clause.Column{Name: "author_sort"}
	case "state":
		selectExprs = append(selectExprs, "(?) as state_sort")
		selectInterface = append(selectInterface, db.Select(`concat(case "group" when 'backlog' then 1 when 'unstarted' then 2 when 'started' then 3 when 'completed' then 4 when 'cancelled' then 5 end, sequence, name, color)`).Where("id = issues.state_id").Model(&dao.State{}))
		order.Column = clause.Column{Name: "state_sort"}
	case "labels":
		selectExprs = append(selectExprs, "array(?) as labels_sort")
		selectInterface = append(selectInterface, db.Select("name").Where("id in (?)", db.Select("label_id").Where("issue_id = issues.id").Model(&dao.IssueLabel{})).Model(&dao.Label{}))
		order.Column = clause.Column{Name: "labels_sort"}
	case "sub_issues_count":
		fallthrough
	case "link_count":
		fallthrough
	case "linked_issues_count":
		fallthrough
	case "attachment_count":
		order.Column = clause.Column{Name: searchParams.OrderByParam}
	case "assignees":
		selectExprs = append(selectExprs, "array(?) as assignees_sort")
		selectInterface = append(selectInterface, db.Select("COALESCE(NULLIF(last_name,''), email)").Where("users.id in (?)", db.Select("assignee_id").Where("issue_id = issues.id").Model(&dao.IssueAssignee{})).Model(&dao.User{}))
		order.Column = clause.Column{Name: searchParams.OrderByParam + "_sort"}
	case "watchers":
		selectExprs = append(selectExprs, "array(?) as watchers_sort")
		selectInterface = append(selectInterface, db.Select("COALESCE(NULLIF(last_name,''), email)").Where("users.id in (?)", db.Select("watcher_id").Where("issue_id = issues.id").Model(&dao.IssueWatcher{})).Model(&dao.User{}))
		order.Column = clause.Column{Name: searchParams.OrderByParam + "_sort"}
	case "search_rank":
		order = nil
		query = query.Order("ts_rank desc")
	default:
		order.Column = clause.Column{Table: "issues", Name: searchParams.OrderByParam}
	}

	if order != nil {
		query = query.Order(*order)
	}
	query = query.Select(strings.Join(selectExprs, ", "), selectInterface...).Limit(searchParams.Limit).Offset(searchParams.Offset)
	return query
}

// SearchIssuesList выполняет поиск задач без группировки и возвращает сырые DAO-объекты.
// Не поддерживает GroupByParam - для группировки используйте GetIssueListData.
// Используется в MCP handlers для прямого доступа к DAO.
func (s *Searcher) SearchIssuesList(ctx context.Context, db *gorm.DB, scope engine.IssueScope) ([]dao.IssueWithCount, int, error) {
	searchParams := scope.Params
	if searchParams.GroupByParam != "" {
		return nil, 0, apierrors.ErrUnsupportedGroup
	}
	if err := resolveScope(scope); err != nil {
		return nil, 0, err
	}

	if searchParams.OnlyCount {
		query := s.buildSearchQuery(ctx, db, scope)
		var count int64
		if err := query.Count(&count).Error; err != nil {
			return nil, 0, err
		}
		return []dao.IssueWithCount{}, int(count), nil
	}

	var (
		issues []dao.IssueWithCount
		count  int64
		eg     errgroup.Group
	)

	eg.Go(func() error {
		query := s.buildSearchQuery(ctx, db, scope)
		return query.Find(&issues).Error
	})

	eg.Go(func() error {
		countParams := *searchParams
		countParams.OnlyCount = true
		countScope := scope
		countScope.Params = &countParams
		countQuery := s.buildSearchQuery(ctx, db, countScope)
		return countQuery.Count(&count).Error
	})

	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}

	PopulateAuthors(issues)

	return issues, int(count), nil
}

// GetIssueListData возвращает данные списка задач без привязки к HTTP контексту
// Используется для переиспользования логики в MCP tools и других местах
// Поддерживает группировку и streaming через callback
func (s *Searcher) GetIssueListData(
	ctx context.Context,
	db *gorm.DB,
	scope engine.IssueScope,
	streamCallback StreamCallback,
) (any, error) {
	db = db.WithContext(ctx)
	searchParams := scope.Params
	if err := resolveScope(scope); err != nil {
		return nil, err
	}
	templateScope := s.propertyTemplateScope(ctx, scope)
	if searchParams.GroupByParam != "" && !slices.Contains(types.IssueGroupFields, searchParams.GroupByParam) {
		templateId, ok := types.ParsePropertyGroupBy(searchParams.GroupByParam)
		if !ok {
			return nil, apierrors.ErrUnsupportedGroup
		}
		var templateExists bool
		if err := db.Model(&dao.ProjectPropertyTemplate{}).Select("count(*) > 0").
			Where("id = ?", templateId).Find(&templateExists).Error; err != nil {
			return nil, err
		}
		if !templateExists {
			return nil, apierrors.ErrPropertyTemplateNotFound
		}
	}

	// OnlyCount - особый случай, считаем через SearchIssuesList
	if searchParams.OnlyCount {
		_, count, err := s.SearchIssuesList(ctx, db, scope)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"count": count,
		}, nil
	}

	if searchParams.GroupByParam != "" {
		query := s.buildSearchQuery(ctx, db, scope)

		groupSize, err := s.getIssuesGroups(ctx, db, scope)
		if err != nil {
			return nil, err
		}

		groupMap := make([]*dto.IssuesGroupResponse, len(groupSize))
		i := 0
		var streamMu sync.Mutex
		totalCount, err := fetchIssuesByGroups( //nolint:contextcheck // контекст привязан к db выше
			db,
			templateScope,
			groupSize,
			query.Session(&gorm.Session{}),
			searchParams,
			func(group dto.IssuesGroupResponse) error {
				if streamCallback == nil {
					groupMap[group.SortId] = &group
					return nil
				}

				// fetchIssuesByGroups вызывает этот callback параллельно из нескольких
				// горутин (errgroup с лимитом), а streamCallback пишет напрямую в
				// http.ResponseWriter. Мьютекс сериализует и доступ к groupMap/i,
				// и сами вызовы streamCallback, иначе конкурентная запись ломает
				// поток компрессии (gzip middleware).
				streamMu.Lock()
				defer streamMu.Unlock()

				groupMap[group.SortId] = &group
				for i < len(groupMap) && groupMap[i] != nil {
					// отсечённые фильтрами группы (skippedGroupCount) в поток не отдаём,
					// но указатель продвигаем — иначе отдача навсегда встаёт перед ними
					if groupMap[i].Count != skippedGroupCount {
						if err := streamCallback(*groupMap[i]); err != nil {
							return err
						}
					}
					i++
				}
				return nil
			})
		if err != nil {
			return nil, err
		}

		// Для streaming возвращаем nil - данные уже отправлены через callback
		if streamCallback != nil {
			return nil, nil
		}

		// Отсечённые фильтрами группы (skippedGroupCount) в ответ не попадают
		issuesGroups := make([]*dto.IssuesGroupResponse, 0, len(groupMap))
		for _, gr := range groupMap {
			if gr == nil || gr.Count == skippedGroupCount {
				continue
			}
			issuesGroups = append(issuesGroups, gr)
		}

		return dto.IssuesGroupedResponse{
			PaginationMeta: dto.PaginationMeta{
				Count:  totalCount,
				Offset: searchParams.Offset,
				Limit:  searchParams.Limit,
			},
			GroupBy: searchParams.GroupByParam,
			Issues:  issuesGroups,
		}, nil
	}

	// Обычный случай (без группировки) - используем SearchIssuesList
	issues, count, err := s.SearchIssuesList(ctx, db, scope)
	if err != nil {
		return nil, err
	}

	paginationMeta := dto.PaginationMeta{
		Count:  count,
		Offset: searchParams.Offset,
		Limit:  searchParams.Limit,
	}

	if searchParams.LightSearch {
		return dto.IssuesLightSearchResponse{
			PaginationMeta: paginationMeta,
			Issues:         utils.SliceToSlice(&issues, func(iwc *dao.IssueWithCount) dto.SearchLightweightIssue { return iwc.ToSearchLightDTO() }),
		}, nil
	}

	dtoIssues := utils.SliceToSlice(&issues, func(iwc *dao.IssueWithCount) dto.IssueWithCount { return *iwc.ToDTO() })
	if err := attachIssuesProperties(db, templateScope, searchParams, dtoIssues); err != nil { //nolint:contextcheck // контекст привязан к db выше
		return nil, err
	}

	return dto.IssuesSearchResponse{
		PaginationMeta: paginationMeta,
		Issues:         dtoIssues,
	}, nil
}

// attachIssuesProperties подкачивает значения дополнительных параметров в задачи
// списка по флагу include_properties (колонки таблицы); видимость шаблонов -
// scope движка. Light-выдачу не трогает
func attachIssuesProperties(db *gorm.DB, templateScope dao.PropertyTemplateScope, searchParams *types.SearchParams, issues []dto.IssueWithCount) error {
	if !searchParams.IncludeProperties || searchParams.LightSearch {
		return nil
	}
	return dao.FillIssuesProperties(db, templateScope, issues)
}

// FormatIssuesToMarkdownTable форматирует список задач в расширенную Markdown таблицу
// Используется для экономии токенов при передаче данных LLM через MCP протокол
func FormatIssuesToMarkdownTable(issues []dao.IssueWithCount, count, offset, limit int) string {
	var sb strings.Builder

	// Заголовок
	sb.WriteString(fmt.Sprintf("### Задачи (найдено: %d, показано: %d, offset: %d)\n\n", count, limit, offset))

	// Если пусто
	if len(issues) == 0 {
		sb.WriteString("Задачи не найдены.\n")
		return sb.String()
	}

	// Заголовок таблицы (расширенный)
	sb.WriteString("| ID | Название | Статус | Приоритет | Исполнители | Наблюдатели | Автор | Создана | Срок | Начало | Завершение | Родитель | Блокирует | Заблокирована | Подзадач | Ссылок | Вложений | Связей | Комментариев | Оценка, мин | Затрачено, мин | Остаток, мин (минус — перерасход) |\n")
	sb.WriteString("|----|----------|--------|-----------|-------------|-------------|-------|---------|------|--------|------------|----------|-----------|---------------|----------|--------|----------|--------|-------------|-------------|----------------|--------------|\n")

	// Строки
	for _, issue := range issues {
		sb.WriteString(issue.ToMCP())
		sb.WriteString("\n")
	}

	return sb.String()
}

func PopulateAuthors(issues []dao.IssueWithCount) {
	for i := range issues {
		if author, ok := cache.UsersCache.LoadAsDAO(issues[i].CreatedById); ok {
			issues[i].Author = author
		}
	}
}
