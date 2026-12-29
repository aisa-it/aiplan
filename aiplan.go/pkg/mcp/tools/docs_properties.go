package tools

import (
	"context"
	"errors"

	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/engine"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/mcp/logger"
	"github.com/mark3labs/mcp-go/mcp"
)

// docPropertyTools - кастомные поля документов: шаблоны общие на пространство.
var docPropertyTools = []Tool{
	{
		mcp.NewTool(
			"get_doc_properties",
			mcp.WithDescription("Кастомные поля документа: все шаблоны полей пространства (template_id, name, type: string/number/boolean) с текущими значениями. Незаполненное поле - значение по умолчанию типа: \"\", null или false"),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("doc_id",
				mcp.Required(),
				mcp.Description("ID документа (UUID)"),
			),
		),
		DocPermissionsMiddleware(getDocPropertiesTool),
	},
	{
		mcp.NewTool(
			"set_doc_property",
			mcp.WithDescription("Установка значения кастомного поля документа. Доступно тем, кто может редактировать документ. Изменение пишется в активность документа"),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(true),
			mcp.WithString("doc_id",
				mcp.Required(),
				mcp.Description("ID документа (UUID)"),
			),
			mcp.WithString("template_id",
				mcp.Required(),
				mcp.Description("UUID шаблона поля (из get_doc_properties)"),
			),
			mcp.WithAny("value",
				mcp.Required(),
				mcp.Description("Значение: строка до 1000 символов для string, число или числовая строка для number, bool для boolean; null - сброс (для string и number также пустая строка)"),
			),
		),
		DocPermissionsMiddleware(setDocPropertyTool),
	},
}

func getDocPropertiesTool(ctx context.Context, d Deps, _ *dao.User, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	docCtx := ctx.Value(docContextKey{}).(docContext)

	props, err := dao.ListDocProperties(d.DB, &docCtx.Doc)
	if err != nil {
		return logger.Error(err), nil
	}
	return mcp.NewToolResultJSON(props)
}

func setDocPropertyTool(ctx context.Context, d Deps, user *dao.User, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	docCtx := ctx.Value(docContextKey{}).(docContext)

	args := request.GetArguments()
	templateId, ok := args["template_id"].(string)
	if !ok || templateId == "" {
		return apierrors.ErrPropertyTemplateNotFound.MCPError(), nil
	}
	value, hasValue := args["value"]
	if !hasValue {
		return mcp.NewToolResultError("value обязателен"), nil
	}

	subject, err := apicontext.LoadDocSubject(d.DB, user, &docCtx.Doc)
	if err != nil {
		return mcpError(err), nil
	}
	// Отказ без своей ошибки движок отдаёт как ErrIssueForbidden — здесь он про документ
	if err := d.Policy.Authorize(ctx, engine.ActionDocPropertySet, subject); err != nil {
		if errors.Is(err, apierrors.ErrIssueForbidden) {
			return apierrors.ErrDocForbidden.MCPError(), nil
		}
		return mcpError(err), nil
	}

	prop, err := d.BL.SetDocProperty(&docCtx.Doc, templateId, value, user)
	if err != nil {
		return mcpError(err), nil
	}
	return mcp.NewToolResultJSON(prop)
}
