package perms

import (
	"context"
	"fmt"
	"slices"

	permissionsattributes "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/permissions/attributes"
	permissionspermissions "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/permissions/permissions"
	propertypb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/properties"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/pkg/errors"
	"github.com/puzpuzpuz/xsync/v4"
)

func (ps *Perms) loadData(ctx context.Context) error {
	ctx, span := ps.tracer.Start(ctx, "perms.load")
	defer span.End()

	if err := ps.loadPermissions(ctx); err != nil {
		return fmt.Errorf("failed to load permissions. %w", err)
	}

	if err := ps.loadAttributes(ctx); err != nil {
		return fmt.Errorf("failed to load attributes. %w", err)
	}

	if err := ps.loadRoles(ctx, 0); err != nil {
		return fmt.Errorf("failed to load roles. %w", err)
	}

	if err := ps.loadRolePermissions(ctx, 0); err != nil {
		return fmt.Errorf("failed to load role permissions. %w", err)
	}

	if err := ps.loadRoleAttributes(ctx, 0); err != nil {
		return fmt.Errorf("failed to load role attributes. %w", err)
	}

	return nil
}

func (ps *Perms) ReloadJob(ctx context.Context, job string) error {
	if job == "" {
		return nil
	}

	if err := ps.loadJobRoles(ctx, job); err != nil {
		return fmt.Errorf("failed to reload job roles for job %s. %w", job, err)
	}

	ps.clearUserCanCacheForJob(job)

	return nil
}

func (ps *Perms) loadPermissions(ctx context.Context) error {
	tPerms := tPerms.AS("cache_perm")
	stmt := tPerms.
		SELECT(
			tPerms.ID,
			tPerms.Namespace,
			tPerms.Service,
			tPerms.Name,
			tPerms.GuardName,
			tPerms.Order,
			tPerms.Icon,
		).
		FROM(tPerms)

	var dest []*cachePerm
	if err := stmt.QueryContext(ctx, ps.db, &dest); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to query permissions. %w", err)
		}
	}

	for _, perm := range dest {
		ps.permsMap.Store(perm.ID, &cachePerm{
			ID:        perm.ID,
			Namespace: perm.Namespace,
			Service:   perm.Service,
			Name:      perm.Name,
			GuardName: BuildGuard(perm.Namespace, perm.Service, perm.Name),
			Order:     perm.Order,
			Icon:      perm.Icon,
		})
		ps.permsGuardToIDMap.Store(BuildGuard(perm.Namespace, perm.Service, perm.Name), perm.ID)
	}

	return nil
}

func (ps *Perms) loadPermissionByGuard(ctx context.Context, guard string) (int64, error) {
	tPerms := tPerms.AS("cache_perm")
	stmt := tPerms.
		SELECT(
			tPerms.ID,
			tPerms.Namespace,
			tPerms.Service,
			tPerms.Name,
			tPerms.GuardName,
			tPerms.Order,
			tPerms.Icon,
		).
		FROM(tPerms)

	if guard != "" {
		stmt = stmt.
			WHERE(tPerms.GuardName.EQ(mysql.String(guard))).
			LIMIT(1)
	}

	perm := cachePerm{}
	if err := stmt.QueryContext(ctx, ps.db, &perm); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return 0, fmt.Errorf("failed to query permissions. %w", err)
		}
	}

	if perm.ID != 0 {
		ps.permsMap.Store(perm.ID, &cachePerm{
			ID:        perm.ID,
			Namespace: perm.Namespace,
			Service:   perm.Service,
			Name:      perm.Name,
			GuardName: BuildGuard(perm.Namespace, perm.Service, perm.Name),
			Order:     perm.Order,
			Icon:      perm.Icon,
		})
		ps.permsGuardToIDMap.Store(BuildGuard(perm.Namespace, perm.Service, perm.Name), perm.ID)
	}

	return perm.ID, nil
}

func (ps *Perms) loadAttributes(ctx context.Context) error {
	tAttrs := table.FivenetRbacAttrs.AS("role_attribute")
	stmt := tAttrs.
		SELECT(
			tAttrs.ID.AS("role_attribute.attr_id"),
			tAttrs.PermissionID,
			tAttrs.Key,
			tAttrs.Type,
			tAttrs.ValidValues,
		).
		FROM(tAttrs)

	var dest []*permissionsattributes.RoleAttribute
	if err := stmt.QueryContext(ctx, ps.db, &dest); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to query attributes. %w", err)
		}
	}

	for _, attr := range dest {
		if err := ps.addOrUpdateAttributeInMap(
			attr.GetPermissionId(),
			attr.GetAttrId(),
			Key(attr.GetKey()),
			permissionsattributes.AttributeTypes(attr.GetType()),
			attr.GetValidValues(),
			propertypb.PropertyScope_PROPERTY_SCOPE_UNSPECIFIED,
		); err != nil {
			return fmt.Errorf("failed to add/update attribute in map. %w", err)
		}
	}

	return nil
}

func (ps *Perms) loadRoles(ctx context.Context, id int64) error {
	stmt := tRoles.
		SELECT(
			tRoles.ID,
			tRoles.Job,
			tRoles.Grade,
		).
		FROM(tRoles)

	if id != 0 {
		stmt = stmt.
			WHERE(tRoles.ID.EQ(mysql.Int64(id)))
	}

	var dest []*permissionspermissions.Role
	if err := stmt.QueryContext(ctx, ps.db, &dest); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to query roles. %w", err)
		}
	}

	for _, role := range dest {
		grades, _ := ps.permsJobsRoleMap.LoadOrCompute(
			role.GetJob(),
			func() (*xsync.Map[int32, int64], bool) {
				return xsync.NewMap[int32, int64](), false
			},
		)
		grades.Store(role.GetGrade(), role.GetId())

		ps.roleIDToJobMap.Store(role.GetId(), role.GetJob())
	}

	return nil
}

func (ps *Perms) loadRolePermissions(ctx context.Context, roleId int64) error {
	stmt := tRolePerms.
		SELECT(
			tRolePerms.RoleID.AS("role_id"),
			tRolePerms.PermissionID.AS("id"),
			tRolePerms.Val.AS("val"),
		).
		FROM(tRolePerms.
			INNER_JOIN(tRoles,
				tRoles.ID.EQ(tRolePerms.RoleID),
			),
		).
		ORDER_BY(
			tRoles.Job.ASC(),
			tRoles.Grade.DESC(),
		)

	if roleId != 0 {
		stmt = stmt.
			WHERE(
				tRoles.ID.EQ(mysql.Int64(roleId)),
			)
	}

	var dest []struct {
		RoleID int64
		ID     int64
		Val    bool
	}
	if err := stmt.QueryContext(ctx, ps.db, &dest); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to query role permissions. %w", err)
		}
	}

	found := map[int64][]int64{}
	for _, rolePerms := range dest {
		perms, _ := ps.permsRoleMap.LoadOrCompute(
			rolePerms.RoleID,
			func() (*xsync.Map[int64, bool], bool) {
				return xsync.NewMap[int64, bool](), false
			},
		)
		perms.Store(rolePerms.ID, rolePerms.Val)

		if _, ok := found[rolePerms.RoleID]; !ok {
			found[rolePerms.RoleID] = []int64{}
		}

		found[rolePerms.RoleID] = append(found[rolePerms.RoleID], rolePerms.ID)
	}

	// Check if any role perms don't exist anymore in the db and need to be deleted
	for rId, list := range found {
		perms, ok := ps.permsRoleMap.Load(rId)
		if !ok {
			continue
		}

		perms.ComputeRange(func(permId int64, value bool) (newValue bool, op xsync.ComputeOp) {
			if !slices.Contains(list, permId) {
				return false, xsync.DeleteOp
			}
			return value, xsync.CancelOp
		})
	}

	ps.clearUserCanCache()

	return nil
}

func (ps *Perms) loadRoleAttributes(ctx context.Context, roleId int64) error {
	tRoleAttrs := table.FivenetRbacRolesAttrs.AS("role_attribute")
	stmt := tRoleAttrs.
		SELECT(
			tRoleAttrs.AttrID,
			tAttrs.PermissionID.AS("role_attribute.permission_id"),
			tRoleAttrs.RoleID,
			tAttrs.Key.AS("role_attribute.key"),
			tAttrs.Type.AS("role_attribute.type"),
			tRoleAttrs.Value.AS("role_attribute.value"),
		).
		FROM(
			tRoleAttrs.
				INNER_JOIN(tAttrs,
					tAttrs.ID.EQ(tRoleAttrs.AttrID),
				),
		)

	if roleId != 0 {
		stmt = stmt.
			WHERE(
				tRoleAttrs.RoleID.EQ(mysql.Int64(roleId)),
			)
	}

	var dest []*permissionsattributes.RoleAttribute
	if err := stmt.QueryContext(ctx, ps.db, &dest); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to query role attributes. %w", err)
		}
	}

	found := map[int64][]int64{}
	for _, ra := range dest {
		ra.GetValue().Default(permissionsattributes.AttributeTypes(ra.GetType()))
		ps.updateRoleAttributeInMap(
			ra.GetRoleId(),
			ra.GetPermissionId(),
			ra.GetAttrId(),
			Key(ra.GetKey()),
			permissionsattributes.AttributeTypes(ra.GetType()),
			ra.GetValue(),
		)

		if _, ok := found[ra.GetRoleId()]; !ok {
			found[ra.GetRoleId()] = []int64{}
		}
		found[ra.GetRoleId()] = append(found[ra.GetRoleId()], ra.GetAttrId())
	}

	// Check if any role attrs that don't exist anymore in the db and need to be deleted
	for rId, list := range found {
		attrRoleMap, ok := ps.attrsRoleMap.Load(rId)
		if !ok {
			continue
		}

		attrRoleMap.ComputeRange(
			func(attrId int64, value *cacheRoleAttr) (newValue *cacheRoleAttr, op xsync.ComputeOp) {
				if !slices.Contains(list, attrId) {
					return nil, xsync.DeleteOp
				}
				return value, xsync.CancelOp
			},
		)
	}

	return nil
}

func (ps *Perms) loadJobRoles(ctx context.Context, job string) error {
	if job == "" {
		if err := ps.loadRolePermissions(ctx, 0); err != nil {
			return fmt.Errorf("failed to load roles permissions for job %s. %w", job, err)
		}

		if err := ps.loadRoleAttributes(ctx, 0); err != nil {
			return fmt.Errorf("failed to load role attributes for job %s. %w", job, err)
		}

		return nil
	}

	roles, err := ps.GetJobRoles(ctx, job)
	if err != nil {
		return err
	}

	// Reconciliation is important for external job changes: roles can be
	// removed, or can have moved to another job while keeping their ID.
	current := map[int32]int64{}
	for _, role := range roles {
		current[role.GetGrade()] = role.GetId()
	}
	if cached, ok := ps.permsJobsRoleMap.Load(job); ok {
		for grade, roleID := range cached.All() {
			if current[grade] != roleID {
				ps.deleteRole(roleID, job, grade)
			}
		}
	}

	for _, role := range roles {
		grades, _ := ps.permsJobsRoleMap.LoadOrCompute(
			role.GetJob(),
			func() (*xsync.Map[int32, int64], bool) {
				return xsync.NewMap[int32, int64](), false
			},
		)
		grades.Store(role.GetGrade(), role.GetId())

		ps.roleIDToJobMap.Store(role.GetId(), role.GetJob())
	}

	for _, role := range roles {
		if err := ps.loadRolePermissions(ctx, role.GetId()); err != nil {
			return fmt.Errorf(
				"failed to load role permissions for job %s, role %d. %w",
				job,
				role.GetId(),
				err,
			)
		}

		if err := ps.loadRoleAttributes(ctx, role.GetId()); err != nil {
			return fmt.Errorf(
				"failed to load role attributes for job %s, role %d. %w",
				job,
				role.GetId(),
				err,
			)
		}
	}

	return nil
}
