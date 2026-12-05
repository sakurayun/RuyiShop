package service

import "errors"

// ErrForbiddenSensitiveRole 操作者权限不足以处理敏感角色（例如非 super-admin 试图分配 admin/super-admin）
var ErrForbiddenSensitiveRole = errors.New("只有超级管理员可以分配或修改敏感角色")

// ErrSensitiveRoleImmutable 试图修改 / 删除一个敏感角色本体
var ErrSensitiveRoleImmutable = errors.New("敏感角色不可修改或删除")

// ErrUserDeleteForbidden 用户不允许删除，仅允许禁用 / 启用
var ErrUserDeleteForbidden = errors.New("用户不允许删除，请改用禁用 / 启用")
