// Кастомные поля документов: шаблоны пространства и значения в документах.
package server

import (
	"errors"
	"net/http"

	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

func (s *Services) addDocPropertyRoutes(workspaceGroup, docGroup *echo.Group) {
	s.workspaceRoute(workspaceGroup, http.MethodGet, "/doc-property-templates/", engine.ActionWorkspaceView, s.getDocPropertyTemplateList)
	s.workspaceRoute(workspaceGroup, http.MethodPost, "/doc-property-templates/", engine.ActionWorkspaceDocPropertyManage, s.createDocPropertyTemplate)
	s.workspaceRoute(workspaceGroup, http.MethodPatch, "/doc-property-templates/:templateId/", engine.ActionWorkspaceDocPropertyManage, s.updateDocPropertyTemplate)
	s.workspaceRoute(workspaceGroup, http.MethodDelete, "/doc-property-templates/:templateId/", engine.ActionWorkspaceDocPropertyManage, s.deleteDocPropertyTemplate)

	s.docRoute(docGroup, http.MethodGet, "/properties/", engine.ActionDocView, s.getDocProperties)
	s.docRoute(docGroup, http.MethodPost, "/properties/:templateId/", engine.ActionDocPropertySet, s.setDocProperty)
}

// getDocPropertyTemplateList godoc
// @id getDocPropertyTemplateList
// @Summary Поля документов: список шаблонов пространства
// @Tags DocProperties
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Success 200 {array} dto.DocPropertyTemplate "Шаблоны полей в порядке sort_order"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Router /api/auth/workspaces/{workspaceSlug}/doc-property-templates/ [get]
func (s *Services) getDocPropertyTemplateList(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	var templates []dao.WorkspaceDocPropertyTemplate
	if err := s.DB(c).Where("workspace_id = ?", workspace.ID).
		Order("sort_order, created_at").
		Find(&templates).Error; err != nil {
		return EError(c, err)
	}

	result := make([]dto.DocPropertyTemplate, 0, len(templates))
	for i := range templates {
		result = append(result, *templates[i].ToDTO())
	}
	return c.JSON(http.StatusOK, result)
}

// createDocPropertyTemplate godoc
// @id createDocPropertyTemplate
// @Summary Поля документов: создание шаблона
// @Description Доступно администратору и владельцу пространства. Типы: string, number, boolean.
// @Tags DocProperties
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param request body dto.CreateDocPropertyTemplateRequest true "Шаблон поля"
// @Success 201 {object} dto.DocPropertyTemplate "Созданный шаблон"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 409 {object} apierrors.DefinedError "Шаблон с таким названием уже есть"
// @Router /api/auth/workspaces/{workspaceSlug}/doc-property-templates/ [post]
func (s *Services) createDocPropertyTemplate(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	var req dto.CreateDocPropertyTemplateRequest
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}
	if !dao.IsDocPropertyType(req.Type) {
		return EErrorDefined(c, apierrors.ErrDocPropertyTypeInvalid)
	}
	name, err := dao.PrepareDocPropertyTemplateName(s.DB(c), workspace.ID, uuid.Nil, req.Name)
	if err != nil {
		return EError(c, err)
	}

	actor := uuid.NullUUID{UUID: user.ID, Valid: true}
	template := dao.WorkspaceDocPropertyTemplate{
		Id:          dao.GenUUID(),
		CreatedById: actor,
		UpdatedById: actor,
		WorkspaceId: workspace.ID,
		Name:        name,
		Type:        req.Type,
		SortOrder:   req.SortOrder,
	}
	if err := s.DB(c).Create(&template).Error; err != nil {
		return docPropertyTemplateSaveError(c, err)
	}
	return c.JSON(http.StatusCreated, template.ToDTO())
}

// updateDocPropertyTemplate godoc
// @id updateDocPropertyTemplate
// @Summary Поля документов: изменение шаблона
// @Description Меняются название и порядок. Тип не меняется: другой type в теле - 400.
// @Tags DocProperties
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param templateId path string true "ID шаблона"
// @Param request body dto.UpdateDocPropertyTemplateRequest true "Изменяемые поля"
// @Success 200 {object} dto.DocPropertyTemplate "Шаблон после изменения"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Шаблон не найден"
// @Failure 409 {object} apierrors.DefinedError "Шаблон с таким названием уже есть"
// @Router /api/auth/workspaces/{workspaceSlug}/doc-property-templates/{templateId}/ [patch]
func (s *Services) updateDocPropertyTemplate(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	template, err := dao.GetDocPropertyTemplate(s.DB(c), workspace.ID, c.Param("templateId"))
	if err != nil {
		return EError(c, err)
	}

	var req dto.UpdateDocPropertyTemplateRequest
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}
	updates, err := docPropertyTemplateUpdates(s.DB(c), template, req)
	if err != nil {
		return EError(c, err)
	}
	updates["updated_by_id"] = user.ID

	if err := s.DB(c).Model(template).Updates(updates).Error; err != nil {
		return docPropertyTemplateSaveError(c, err)
	}
	if err := s.DB(c).Where("id = ?", template.Id).First(template).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusOK, template.ToDTO())
}

// deleteDocPropertyTemplate godoc
// @id deleteDocPropertyTemplate
// @Summary Поля документов: удаление шаблона
// @Description Удаляет шаблон и его значения во всех документах пространства. История изменений остаётся.
// @Tags DocProperties
// @Security ApiKeyAuth
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param templateId path string true "ID шаблона"
// @Success 204 "Шаблон удалён"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Шаблон не найден"
// @Router /api/auth/workspaces/{workspaceSlug}/doc-property-templates/{templateId}/ [delete]
func (s *Services) deleteDocPropertyTemplate(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	workspace := apiContext.GetWorkspace()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	template, err := dao.GetDocPropertyTemplate(s.DB(c), workspace.ID, c.Param("templateId"))
	if err != nil {
		return EError(c, err)
	}
	if err := s.DB(c).Transaction(func(tx *gorm.DB) error {
		return dao.DeleteDocPropertyTemplate(tx, template)
	}); err != nil {
		return EError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// getDocProperties godoc
// @id getDocProperties
// @Summary Поля документов: значения в документе
// @Description Все шаблоны пространства с текущими значениями; незаполненное поле - значение по умолчанию типа ("" / null / false).
// @Tags DocProperties
// @Security ApiKeyAuth
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param docId path string true "ID документа"
// @Success 200 {array} dto.DocProperty "Поля документа"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Router /api/auth/workspaces/{workspaceSlug}/doc/{docId}/properties/ [get]
func (s *Services) getDocProperties(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	doc := apiContext.GetDoc()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}

	props, err := dao.ListDocProperties(s.DB(c), doc)
	if err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusOK, props)
}

// setDocProperty godoc
// @id setDocProperty
// @Summary Поля документов: установка значения
// @Description Доступно тем, кто может редактировать документ. null - сброс поля.
// @Tags DocProperties
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param workspaceSlug path string true "Slug рабочего пространства"
// @Param docId path string true "ID документа"
// @Param templateId path string true "ID шаблона"
// @Param request body dto.SetDocPropertyRequest true "Значение"
// @Success 200 {object} dto.DocProperty "Поле с новым значением"
// @Failure 400 {object} apierrors.DefinedError "Значение не подходит к типу поля"
// @Failure 403 {object} apierrors.DefinedError "Доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Шаблон не найден"
// @Router /api/auth/workspaces/{workspaceSlug}/doc/{docId}/properties/{templateId}/ [post]
func (s *Services) setDocProperty(c echo.Context) error {
	apiContext := apicontext.GetContext(c)
	doc := apiContext.GetDoc()
	if apiContext.Error() != nil {
		return EError(c, apiContext.Error())
	}
	user := apiContext.GetUser()

	var req dto.SetDocPropertyRequest
	if err := c.Bind(&req); err != nil {
		return EError(c, err)
	}

	prop, err := s.business.SetDocProperty(doc, c.Param("templateId"), req.Value, user)
	if err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusOK, prop)
}

// docPropertyTemplateUpdates - проверенные изменения шаблона из тела PATCH
func docPropertyTemplateUpdates(db *gorm.DB, template *dao.WorkspaceDocPropertyTemplate, req dto.UpdateDocPropertyTemplateRequest) (map[string]any, error) {
	if req.Type != nil && *req.Type != template.Type {
		return nil, apierrors.ErrDocPropertyTypeImmutable
	}
	updates := map[string]any{}
	if req.Name != nil {
		name, err := dao.PrepareDocPropertyTemplateName(db, template.WorkspaceId, template.Id, *req.Name)
		if err != nil {
			return nil, err
		}
		updates["name"] = name
	}
	if req.SortOrder != nil {
		updates["sort_order"] = *req.SortOrder
	}
	return updates, nil
}

// docPropertyTemplateSaveError - гонка двух одинаковых названий упирается
// в уникальный индекс, а не в предварительную проверку
func docPropertyTemplateSaveError(c echo.Context, err error) error {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return EErrorDefined(c, apierrors.ErrDocPropertyNameExists)
	}
	return EError(c, err)
}
