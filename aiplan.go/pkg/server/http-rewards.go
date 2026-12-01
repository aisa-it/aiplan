// Награды (бейджи) пользователей: чтение для всех, выдача и снятие — в админке.
package server

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aisa-it/aiplan/aiplan.go/pkg/apierrors"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dao"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/dto"
	"github.com/aisa-it/aiplan/aiplan.go/pkg/utils"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v4"
)

const (
	rewardDefaultIcon    = "🏆"
	rewardTitleMaxLength = 100
	// Составной эмодзи (семья, флаг региона) занимает до 7–8 рун.
	rewardIconMaxLength = 16
)

type RewardCreateRequest struct {
	Title string `json:"title"`
	Icon  string `json:"icon"` // эмодзи; пусто — значок по умолчанию
}

// normalize приводит запрос к сохраняемому виду и сообщает, корректен ли он.
func (r *RewardCreateRequest) normalize() bool {
	r.Title = strings.TrimSpace(r.Title)
	r.Icon = strings.TrimSpace(r.Icon)
	if r.Icon == "" {
		r.Icon = rewardDefaultIcon
	}

	if r.Title == "" || utf8.RuneCountInString(r.Title) > rewardTitleMaxLength {
		return false
	}
	if utf8.RuneCountInString(r.Icon) > rewardIconMaxLength {
		return false
	}
	// Значок — эмодзи, а не подпись: буквы и пробелы в нём не допускаются.
	return !strings.ContainsFunc(r.Icon, func(c rune) bool {
		return unicode.IsLetter(c) || unicode.IsSpace(c)
	})
}

// getUserRewardList godoc
// @id getUserRewardList
// @Summary Пользователи: награды пользователя
// @Description Возвращает награды пользователя в порядке выдачи. Для неизвестного пользователя — пустой список
// @Tags Users
// @Security ApiKeyAuth
// @Produce json
// @Param userId path string true "ID пользователя"
// @Success 200 {array} dto.Reward "Награды пользователя"
// @Failure 500 {object} apierrors.DefinedError "Внутренняя ошибка сервера"
// @Router /api/auth/users/{userId}/rewards/ [get]
func (s *Services) getUserRewardList(c echo.Context) error {
	// Ручку зовёт всплывающая карточка пользователя: отсутствие пользователя
	// для неё не ошибка, а пустой набор наград.
	userId, err := uuid.FromString(c.Param("userId"))
	if err != nil {
		return c.JSON(http.StatusOK, []dto.Reward{})
	}
	return s.respondUserRewards(c, userId)
}

func (s *Services) respondUserRewards(c echo.Context, userId uuid.UUID) error {
	var rewards []dao.Reward
	if err := s.DB(c).Where("user_id = ?", userId).Order("created_at").Find(&rewards).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusOK, utils.SliceToSlice(&rewards, func(r *dao.Reward) dto.Reward { return *r.ToDTO() }))
}

// getUserRewards godoc
// @id getUserRewards
// @Summary Пользователи: список наград пользователя
// @Description Возвращает награды пользователя в порядке выдачи
// @Tags AdminPanel
// @Security ApiKeyAuth
// @Produce json
// @Param userId path string true "ID пользователя"
// @Success 200 {array} dto.Reward "Награды пользователя"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Пользователь не найден"
// @Failure 500 {object} apierrors.DefinedError "Внутренняя ошибка сервера"
// @Router /api/auth/admin/users/{userId}/rewards/ [get]
func (s *Services) getUserRewards(c echo.Context) error {
	userId, err := uuid.FromString(c.Param("userId"))
	if err != nil {
		return EErrorDefined(c, apierrors.ErrInvalidID)
	}
	return s.respondUserRewards(c, userId)
}

// createUserReward godoc
// @id createUserReward
// @Summary Пользователи: выдача награды
// @Description Выдаёт пользователю награду с названием и значком-эмодзи
// @Tags AdminPanel
// @Security ApiKeyAuth
// @Accept json
// @Produce json
// @Param userId path string true "ID пользователя"
// @Param data body RewardCreateRequest true "Название и значок награды"
// @Success 201 {object} dto.Reward "Выданная награда"
// @Failure 400 {object} apierrors.DefinedError "Некорректные данные награды"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Пользователь не найден"
// @Failure 500 {object} apierrors.DefinedError "Внутренняя ошибка сервера"
// @Router /api/auth/admin/users/{userId}/rewards/ [post]
func (s *Services) createUserReward(c echo.Context) error {
	userId, err := uuid.FromString(c.Param("userId"))
	if err != nil {
		return EErrorDefined(c, apierrors.ErrInvalidID)
	}

	var req RewardCreateRequest
	if err := c.Bind(&req); err != nil || !req.normalize() {
		return EErrorDefined(c, apierrors.ErrRewardBadRequest)
	}

	reward := dao.Reward{UserId: userId, Title: req.Title, Icon: req.Icon}
	if err := s.DB(c).Create(&reward).Error; err != nil {
		return EError(c, err)
	}
	return c.JSON(http.StatusCreated, reward.ToDTO())
}

// deleteUserReward godoc
// @id deleteUserReward
// @Summary Пользователи: снятие награды
// @Description Удаляет награду пользователя
// @Tags AdminPanel
// @Security ApiKeyAuth
// @Param userId path string true "ID пользователя"
// @Param rewardId path string true "ID награды"
// @Success 204 "Награда снята"
// @Failure 400 {object} apierrors.DefinedError "Некорректный ID"
// @Failure 403 {object} apierrors.DefinedError "Ошибка: доступ запрещен"
// @Failure 404 {object} apierrors.DefinedError "Награда не найдена"
// @Failure 500 {object} apierrors.DefinedError "Внутренняя ошибка сервера"
// @Router /api/auth/admin/users/{userId}/rewards/{rewardId}/ [delete]
func (s *Services) deleteUserReward(c echo.Context) error {
	rewardId, err := uuid.FromString(c.Param("rewardId"))
	if err != nil {
		return EErrorDefined(c, apierrors.ErrInvalidID)
	}

	res := s.DB(c).Where("id = ? and user_id = ?", rewardId, c.Param("userId")).Delete(&dao.Reward{})
	if res.Error != nil {
		return EError(c, res.Error)
	}
	if res.RowsAffected == 0 {
		return EErrorDefined(c, apierrors.ErrRewardNotFound)
	}
	return c.NoContent(http.StatusNoContent)
}
