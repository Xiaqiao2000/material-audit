import {
  createRouter,
  createWebHistory,
  type RouteLocationNormalizedLoaded,
  type RouteRecordRaw,
} from 'vue-router'
import { useAuthStore, type UserRole } from '@/stores/auth'
import UserLayout from '@/layouts/UserLayout.vue'

export const DEFAULT_HOME_PATH = '/workbench'

export type RouteAccessDecision = 'allow' | 'unauthenticated' | 'forbidden'

export function resolvePostAuthTarget(rawRedirect: unknown): string {
  if (typeof rawRedirect !== 'string') {
    return DEFAULT_HOME_PATH
  }

  const trimmed = rawRedirect.trim()
  if (
    !trimmed ||
    !trimmed.startsWith('/') ||
    trimmed.startsWith('//') ||
    trimmed.startsWith('/\\') ||
    /[\r\n]/.test(trimmed)
  ) {
    return DEFAULT_HOME_PATH
  }

  const rawPathname = trimmed.split(/[?#]/, 1)[0] ?? ''
  const normalizedPathname =
    rawPathname.length > 1 ? rawPathname.replace(/\/+$/, '') : rawPathname

  if (
    normalizedPathname === '/login' ||
    normalizedPathname === '/admin/login' ||
    normalizedPathname === '/403'
  ) {
    return DEFAULT_HOME_PATH
  }

  return trimmed
}

export function evaluateRouteAccess(
  target: Pick<RouteLocationNormalizedLoaded, 'matched'>,
  isAuthenticated: boolean,
  userRole?: UserRole | null,
): RouteAccessDecision {
  const requiresAuth = target.matched.some((record) => Boolean(record.meta?.requiresAuth))
  if (requiresAuth && !isAuthenticated) {
    return 'unauthenticated'
  }

  for (const record of target.matched) {
    const requiredRole = record.meta?.role as UserRole | undefined
    if (requiredRole && userRole !== requiredRole) {
      return 'forbidden'
    }
    const requiredRoles = record.meta?.roles as UserRole[] | undefined
    if (
      Array.isArray(requiredRoles) &&
      requiredRoles.length > 0 &&
      (!userRole || !requiredRoles.includes(userRole))
    ) {
      return 'forbidden'
    }
  }

  return 'allow'
}

const WORKSPACE_ROLES: UserRole[] = ['user', 'manager', 'admin']

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'login',
    component: () => import('@/views/LoginView.vue'),
    meta: { public: true, title: '登录' },
  },
  {
    path: '/admin/login',
    name: 'admin-login',
    redirect: (to) => ({ path: '/login', query: to.query }),
    meta: { public: true, title: '登录' },
  },
  {
    path: '/403',
    name: 'forbidden',
    component: () => import('@/views/ForbiddenView.vue'),
    meta: { requiresAuth: true, title: '无权访问' },
  },
  {
    path: '/',
    component: UserLayout,
    meta: { requiresAuth: true, roles: WORKSPACE_ROLES },
    redirect: DEFAULT_HOME_PATH,
    children: [
      {
        path: 'workbench',
        name: 'workbench',
        component: () => import('@/views/WorkbenchView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '我的工作台' },
      },
      {
        path: 'manual',
        name: 'user-manual',
        component: () => import('@/views/UserManualView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '使用手册' },
      },
      {
        path: 'document-center',
        redirect: '/document-center/projects',
      },
      {
        path: 'document-center/projects',
        name: 'center-projects',
        component: () => import('@/views/CenterProjectsView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '维保项目' },
      },
      {
        path: 'document-center/documents',
        name: 'center-documents',
        component: () => import('@/views/CenterDocumentsView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '文档审核' },
      },
      {
        path: 'materials',
        name: 'materials',
        component: () => import('@/views/MaterialsView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '资料管理' },
      },
      {
        path: 'rules',
        name: 'rules',
        component: () => import('@/views/RulesView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '审核规则管理' },
      },
      {
        path: 'rules/contract-templates',
        name: 'contract-templates',
        component: () => import('@/views/ContractTemplatesView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '合同规则提示词模板' },
      },
      {
        path: 'rules/contracts',
        name: 'contract-rules',
        component: () => import('@/views/ContractRulesView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '合同规则待确认' },
      },
      {
        path: 'audits/new',
        name: 'audit-execute',
        component: () => import('@/views/AuditExecuteView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '执行审核' },
      },
      {
        path: 'reports',
        name: 'audit-reports',
        component: () => import('@/views/AuditReportsListView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '审核报告' },
      },
      {
        path: 'audits/:id',
        name: 'audit-report',
        component: () => import('@/views/AuditReportView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '审核报告' },
      },
      {
        path: 'approvals',
        name: 'approvals',
        component: () => import('@/views/ApprovalsListView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '审批中心' },
      },
      {
        path: 'approvals/:id',
        name: 'approval-detail',
        component: () => import('@/views/ApprovalDetailView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '审批详情' },
      },
      {
        path: 'reaudit',
        name: 'reaudit',
        component: () => import('@/views/ReauditView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '资料复审' },
      },
      {
        path: 'records',
        name: 'records',
        component: () => import('@/views/RecordsView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '记录管理' },
      },
      {
        path: 'models',
        name: 'models',
        component: () => import('@/views/ModelsView.vue'),
        meta: { requiresAuth: true, roles: WORKSPACE_ROLES, title: '模型管理' },
      },
      {
        path: 'admin',
        redirect: '/admin/users',
        meta: { requiresAuth: true, role: 'admin' },
      },
      {
        path: 'admin/users',
        name: 'admin-users',
        component: () => import('@/views/AdminUsersView.vue'),
        meta: { requiresAuth: true, role: 'admin', title: '用户管理' },
      },
    ],
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/views/NotFoundView.vue'),
    meta: { public: true, title: '页面不存在' },
  },
]

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
})

router.beforeEach(async (to) => {
  const authStore = useAuthStore()
  await authStore.ensureInitialized()

  if (to.path === '/admin/login') {
    return { path: '/login', query: to.query }
  }

  if (authStore.hasPendingSessionVerification) {
    return true
  }

  if (to.path === '/login') {
    if (authStore.isAuthenticated) {
      return resolvePostAuthTarget(to.query.redirect)
    }
    return true
  }

  const access = evaluateRouteAccess(to, authStore.isAuthenticated, authStore.user?.role)
  if (access === 'unauthenticated') {
    return { path: authStore.getLoginPath(), query: { redirect: to.fullPath } }
  }
  if (access === 'forbidden') {
    return '/403'
  }

  return true
})

router.afterEach((to) => {
  const title = to.meta.title as string | undefined
  document.title = title ? `${title} · AI材料自动审核工具` : 'AI材料自动审核工具'
})

export default router
