// Совместимость адресов комментариев документа с неэкранированным путём.
package server

import (
	"strings"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
)

const docCommentsSegment = "/comments/"

// rawDocCommentParams разбирает адрес комментария, в котором путь документа
// из слагов пришёл с «/» как есть: doc/roditel/dokument/comments/<uuid>/.
// Ссылки с таким адресом уже сохранены в текстах, поэтому поддерживаются на сервере.
//
// Вешается на запасной роут doc/*: до него доходят только адреса, не принятые
// ручками с :docId. Хвост из comments и UUID однозначен; остальные ручки
// документа так не разбираются — слаг может совпасть с их именем.
// Параметры подставляются до проверки прав: она уже загружает документ.
func rawDocCommentParams(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		rest := strings.Trim(c.Param("*"), "/")
		i := strings.LastIndex(rest, docCommentsSegment)
		if i <= 0 {
			return echo.ErrNotFound
		}
		docRef, commentId := rest[:i], rest[i+len(docCommentsSegment):]
		if _, err := uuid.FromString(commentId); err != nil {
			return echo.ErrNotFound
		}

		workspaceSlug := c.Param("workspaceSlug")
		c.SetParamNames("workspaceSlug", "docId", "commentId")
		c.SetParamValues(workspaceSlug, docRef, commentId)
		return next(c)
	}
}
