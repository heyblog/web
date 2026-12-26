import type { SessionUser } from '../../api/auth/auth.types.ts';

export interface ManagementNavigationItem {
  readonly label: string;
  readonly href: string;
  readonly description: string;
}

export function canManageSites(user: Pick<SessionUser, 'role' | 'permissions'>): boolean {
  return (
    user.role === 'SYS_ADMIN' || (user.role === 'ADMIN' && user.permissions.includes('site.manage'))
  );
}

export function canManageTasks(user: Pick<SessionUser, 'role' | 'permissions'>): boolean {
  return (
    user.role === 'SYS_ADMIN' || (user.role === 'ADMIN' && user.permissions.includes('task.manage'))
  );
}
export function canViewDeploymentStatus(user: Pick<SessionUser, 'role'>): boolean {
  return user.role === 'SYS_ADMIN';
}

export function managementNavigation(
  user: Pick<SessionUser, 'role' | 'permissions'>,
): readonly ManagementNavigationItem[] {
  const items: ManagementNavigationItem[] = [];
  if (canManageSites(user)) {
    items.push({
      label: '站点管理',
      href: '/management/sites',
      description: '检索站点并处理收录状态',
    });
  }
  if (
    user.role === 'SYS_ADMIN' ||
    (user.role === 'ADMIN' && user.permissions.includes('taxonomy.manage'))
  ) {
    items.push({
      label: '标签管理',
      href: '/management/tags',
      description: '维护标签、分类与级联关系',
    });
  }
  if (
    user.role === 'SYS_ADMIN' ||
    (user.role === 'ADMIN' && user.permissions.includes('announcement.manage'))
  ) {
    items.push({
      label: '公告管理',
      href: '/management/announcements',
      description: '管理主公告与横幅公告',
    });
  }
  if (
    user.role === 'SYS_ADMIN' ||
    (user.role === 'ADMIN' && user.permissions.includes('site_audit.review'))
  ) {
    items.push({
      label: '站点认证审核',
      href: '/management/site-claims',
      description: '认证申请与站点归属',
    });
    items.push({
      label: '站点申请审核',
      href: '/management/site-submissions',
      description: '查看申请、差异与审核结果',
    });
  }
  if (
    user.role === 'SYS_ADMIN' ||
    (user.role === 'ADMIN' && user.permissions.includes('user.manage'))
  ) {
    items.push({
      label: '用户管理',
      href: '/management/users',
      description: '管理账号、资料与授权',
    });
  }
  if (canManageTasks(user)) {
    items.push({
      label: '后台任务中心',
      href: '/management/tasks',
      description: '管理检测、RSS 调度与执行记录',
    });
    items.push({
      label: user.role === 'SYS_ADMIN' ? 'Edge 管理' : 'Edge 诊断',
      href: '/management/edge',
      description:
        user.role === 'SYS_ADMIN' ? '管理连接、公钥与试请求' : '检查平台配置，发送试请求',
    });
  }
  if (user.role === 'SYS_ADMIN') {
    items.push({
      label: '数据备份',
      href: '/management/database-backup',
      description: '导出和恢复完整业务数据',
    });
    items.push({
      label: 'API 调用凭证',
      href: '/management/api-keys',
      description: '签发、轮换与撤销服务凭证',
    });
  }
  return items;
}
