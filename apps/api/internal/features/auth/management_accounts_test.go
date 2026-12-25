package auth

import (
	"errors"
	"testing"
)

func TestManagementAccountAuthority(t *testing.T) {
	for _, test := range []struct {
		name    string
		actor   Role
		target  string
		kind    string
		allowed bool
	}{
		{"system manages user", RoleSysAdmin, "USER", "profile", true},
		{"system manages administrator", RoleSysAdmin, "ADMIN", "status", true},
		{"administrator manages user", RoleAdmin, "USER", "profile", true},
		{"administrator target requires system role", RoleAdmin, "ADMIN", "profile", false},
		{"system target requires system role", RoleAdmin, "SYS_ADMIN", "sessions/revoke", false},
		{"promotion requires system role", RoleAdmin, "USER", "role", false},
		{"system promotes user", RoleSysAdmin, "USER", "role", true},
		{"system changes another system account role", RoleSysAdmin, "SYS_ADMIN", "role", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			actor := User{Role: test.actor, Permissions: []Permission{PermissionUserManage}}
			target := dbUser{Role: test.target}
			err := authorizeManagedMutation(actor, target, managedMutation{Kind: test.kind, Role: RoleAdmin}, nil)
			if (err == nil) != test.allowed {
				t.Fatalf("authorization=%v allowed=%v", err, test.allowed)
			}
		})
	}
}

func TestPermissionReplacementScope(t *testing.T) {
	manager := User{Role: RoleAdmin, Permissions: []Permission{PermissionUserManage}}
	system := User{Role: RoleSysAdmin}
	limited := []Permission{PermissionUserManage}
	broader := []Permission{PermissionUserManage, PermissionSiteManage}
	for _, test := range []struct {
		name                string
		actor               User
		existing, requested []Permission
		want                string
	}{
		{"revoke within scope", manager, limited, nil, ""},
		{"implicit revocation", manager, broader, limited, "permission_scope_exceeded"},
		{"clear all", manager, broader, nil, "permission_scope_exceeded"},
		{"grant outside scope", manager, nil, broader, "permission_scope_exceeded"},
		{"system revokes all", system, broader, nil, ""},
		{"new feedback grant", system, nil, []Permission{PermissionFeedbackReview}, "invalid_permission"},
		{"keep reserved feedback grant", system, []Permission{PermissionFeedbackReview}, []Permission{PermissionFeedbackReview}, ""},
		{"unknown", system, nil, []Permission{"unknown"}, "invalid_permission"},
		{"duplicate", system, nil, []Permission{PermissionUserManage, PermissionUserManage}, "duplicate_permission"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validatePermissions(test.actor, dbUser{Role: string(RoleAdmin)}, test.existing, test.requested)
			if err == nil && test.want == "" {
				return
			}
			var failure *AuthError
			if !errors.As(err, &failure) || failure.Code != test.want {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
}
