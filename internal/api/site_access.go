package api

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MarkoPoloResearchLab/loopaware/internal/model"
)

func sitesVisibleToUserQuery(ctx context.Context, database *gorm.DB, currentUser *CurrentUser) *gorm.DB {
	query := database.WithContext(ctx).Model(&model.Site{})
	if currentUser.hasRole(RoleAdmin) {
		return query
	}
	normalizedEmail := currentUser.normalizedEmail()
	teamMemberships := database.WithContext(ctx).Model(&model.SiteTeamMember{}).Select("site_id").Where(map[string]any{"email": normalizedEmail})
	return query.Where(clause.Or(
		managedSiteCondition(normalizedEmail),
		field.ContainsSubQuery([]field.Expr{field.NewString("", "id")}, teamMemberships),
	))
}

func managedSiteCondition(email string) clause.Expression {
	return clause.Or(field.NewString("", "owner_email").Lower().Eq(email), field.NewString("", "creator_email").Lower().Eq(email))
}

func currentUserCanViewSite(ctx context.Context, database *gorm.DB, currentUser *CurrentUser, site model.Site) bool {
	if currentUser.canManageSite(site) {
		return true
	}
	if currentUser == nil {
		return false
	}
	allowed, err := siteMembership(ctx, database, currentUser, site)
	return err == nil && allowed
}

func siteMembership(ctx context.Context, database *gorm.DB, currentUser *CurrentUser, site model.Site) (bool, error) {
	if database == nil {
		return false, nil
	}
	normalizedEmail := currentUser.normalizedEmail()
	if normalizedEmail == "" || strings.TrimSpace(site.ID) == "" {
		return false, nil
	}
	var membership model.SiteTeamMember
	err := database.WithContext(ctx).
		Select("id").
		Where(map[string]any{"site_id": site.ID, "email": normalizedEmail}).
		First(&membership).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}
