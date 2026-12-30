// Пакет предоставляет middleware для обработки поисковых фильтров в приложении AIPlan.
// Он извлекает ID фильтра из параметров запроса, ищет соответствующий фильтр в базе данных и передает его в контекст обработчика.
//
// Основные возможности:
//   - Получение поискового фильтра по ID из URL.
//   - Поиск фильтра в базе данных.
//   - Передача фильтра в контекст обработчика для дальнейшего использования.
package server

import (
	"encoding/hex"
	"hash/crc32"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	apicontext "github.com/aisa-it/aiplan/aiplan.go/pkg/api-context"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/gofrs/uuid"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"gorm.io/gorm"
)

// ServerHeader middleware adds a `Server` header to the response.
func ServerHeader(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		c.Response().Header().Set(echo.HeaderServer, "AIPlan")
		return next(c)
	}
}

// PodHeader middleware adds a X-Pod-Name header with pod name to response for balancer debug
func PodHeader(next echo.HandlerFunc) echo.HandlerFunc {
	podName := os.Getenv("POD_NAME")
	return func(c echo.Context) error {
		if podName != "" {
			c.Response().Header().Set("X-Pod-Name", podName)
		}
		return next(c)
	}
}

// Запрет методов, если включен демо-режим
func DemoMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if cfg.Demo {
			return EErrorDefined(c, apierrors.ErrDemo)
		}
		return next(c)
	}
}

func (s *Services) SearchFiltersMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		exists, err := dao.IsSearchFilterExists(s.DB(c), c.Param("filterId"))
		if err != nil {
			return EError(c, err)
		}
		if !exists {
			return EErrorDefined(c, apierrors.ErrSearchFilterNotFound)
		}
		return next(c)
	}
}

// DictionariesMiddleware - guard существования справочника проекта; сама загрузка
// лениво в ручке через apicontext.GetDictionary()
func (s *Services) DictionariesMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		exists, err := dao.IsDictionaryExists(s.DB(c), c.Param("dictionaryId"))
		if err != nil {
			return EError(c, err)
		}
		if !exists {
			return EErrorDefined(c, apierrors.ErrDictionaryNotFound)
		}
		return next(c)
	}
}

// NewSPACacheMiddleware расставляет кеширование статики фронта. Навсегда кешируются
// только файлы с хэшем сборки в имени; HTML, сервис-воркер и манифест браузер обязан
// перепроверять, иначе после обновления клиенты остаются на старой сборке.
func NewSPACacheMiddleware(config middleware.StaticConfig) echo.MiddlewareFunc {
	assetRegexp := regexp.MustCompile(`\.(js|css|png|jpg|jpeg|gif|ico|svg|woff|woff2)$`)
	// Имена без хэша, содержимое которых меняется от сборки к сборке.
	unhashed := map[string]struct{}{"/sw.js": struct{}{}, "/manifest.json": struct{}{}}

	exists := func(name string) bool {
		f, err := config.Filesystem.Open(path.Join(config.Root, name))
		if err != nil {
			return false
		}
		f.Close()
		return true
	}

	indexETag := ""
	if f, err := config.Filesystem.Open(path.Join(config.Root, "index.html")); err != nil {
		slog.Error("Open SPA index file, ETag disabled", "err", err)
	} else {
		h := crc32.NewIEEE()
		if _, err := io.Copy(h, f); err != nil {
			slog.Error("Read SPA index file, ETag disabled", "err", err)
		} else {
			indexETag = `"` + hex.EncodeToString(h.Sum(nil)) + `"`
		}
		f.Close()
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if config.Skipper != nil && config.Skipper(c) {
				return next(c)
			}

			// AddTrailingSlash дописывает слеш ко всем путям, в том числе к файлам.
			p := strings.TrimSuffix(c.Request().URL.Path, "/")
			header := c.Response().Header()

			if _, ok := unhashed[p]; ok {
				header.Set(echo.HeaderCacheControl, "no-cache")
				return next(c)
			}

			if assetRegexp.MatchString(p) {
				if exists(p) {
					header.Set(echo.HeaderCacheControl, "public, max-age=31536000, immutable")
					return next(c)
				}
				// Чанк старой сборки: без 404 static отдал бы index.html,
				// и браузер получил бы HTML вместо скрипта.
				if strings.HasPrefix(p, "/assets/") {
					return echo.ErrNotFound
				}
			}

			header.Set(echo.HeaderCacheControl, "no-cache")

			// Всё, чего нет среди файлов, static отдаёт как index.html.
			isIndex := p == "" || p == "/index.html" || !exists(p)
			if !isIndex || indexETag == "" {
				return next(c)
			}
			header.Set("ETag", indexETag)
			if c.Request().Header.Get("If-None-Match") == indexETag {
				return c.NoContent(http.StatusNotModified)
			}
			return next(c)
		}
	}
}

func NewJitsiTokenLogMiddleware(db *gorm.DB) func(echo.HandlerFunc) echo.HandlerFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			var userId uuid.UUID
			var workspaceId uuid.NullUUID
			var room string

			apiContext := apicontext.GetContext(c)
			if apiContext == nil || apiContext.GetUser() == nil {
				slog.Warn("Jitsi token logger unsupported route", "route", c.Path(), "url", c.Request().URL)
				return next(c)
			}
			userId = apiContext.GetUser().ID
			room = c.Param("room")

			if ws := apiContext.GetWorkspace(); ws != nil {
				workspaceId = uuid.NullUUID{Valid: true, UUID: ws.ID}
				room = ws.Slug
			}

			logLine := &dao.JitsiTokenLog{
				UserId:      userId,
				WorkspaceId: workspaceId,
				Room:        room,
				IP:          c.RealIP(),
				UAgent:      c.Request().UserAgent(),
			}

			if err := db.Save(logLine).Error; err != nil {
				slog.Error("Save jitsi token request log", "err", err)
			}

			return next(c)
		}
	}
}
