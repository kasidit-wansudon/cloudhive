import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { afterSignIn } from '@/lib/invitation'

const routes: RouteRecordRaw[] = [
  {
    path: '/',
    name: 'landing',
    component: () => import('@/views/landing/LandingView.vue'),
    meta: { requiresAuth: false, title: 'CloudHive - Multi-tenant SaaS Platform' },
  },
  {
    path: '/login',
    name: 'login',
    component: () => import('@/views/auth/LoginView.vue'),
    meta: { requiresAuth: false, guestOnly: true, title: 'Sign In' },
  },
  {
    path: '/oauth/callback',
    name: 'oauth-callback',
    component: () => import('@/views/auth/LoginView.vue'),
    meta: { requiresAuth: false, title: 'Signing in' },
    // The worker puts the token pair in the URL fragment after a social sign-in.
    beforeEnter: async () => {
      const f = new URLSearchParams(window.location.hash.slice(1))
      const accessToken = f.get('accessToken')
      const refreshToken = f.get('refreshToken')
      history.replaceState(null, '', '/oauth/callback') // drop the tokens from the address bar
      if (!accessToken || !refreshToken) return { name: 'login', query: { oauth_error: 'failed' } }
      try {
        await useAuthStore().loginWithTokens({ accessToken, refreshToken, expiresAt: Number(f.get('expiresAt')) })
        return afterSignIn()
      } catch {
        return { name: 'login', query: { oauth_error: 'failed' } }
      }
    },
  },
  {
    path: '/register',
    name: 'register',
    component: () => import('@/views/auth/RegisterView.vue'),
    meta: { requiresAuth: false, guestOnly: true, title: 'Create Account' },
  },
  {
    path: '/invite',
    name: 'invite',
    component: () => import('@/views/invite/InviteView.vue'),
    meta: { requiresAuth: false, title: 'Invitation' },
  },
  {
    path: '/dashboard',
    name: 'dashboard',
    component: () => import('@/views/dashboard/DashboardView.vue'),
    meta: { requiresAuth: true, title: 'Dashboard' },
  },
  {
    path: '/billing',
    name: 'billing',
    component: () => import('@/views/billing/BillingView.vue'),
    meta: { requiresAuth: true, title: 'Billing' },
  },
  {
    path: '/settings',
    name: 'settings',
    component: () => import('@/views/settings/SettingsView.vue'),
    // account: stays open when the current organization is suspended
    meta: { requiresAuth: true, account: true, title: 'Settings' },
  },
  {
    path: '/admin',
    name: 'admin',
    component: () => import('@/views/admin/AdminDashboardView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Admin Dashboard' },
  },
  {
    path: '/admin/tenants',
    name: 'admin-tenants',
    component: () => import('@/views/admin/TenantsView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Manage Tenants' },
  },
  {
    path: '/admin/users',
    name: 'admin-users',
    component: () => import('@/views/admin/UsersView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Manage Users' },
  },
  {
    path: '/admin/audit',
    name: 'admin-audit',
    component: () => import('@/views/admin/AuditLogView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true, title: 'Audit Log' },
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior(_to, _from, savedPosition) {
    return savedPosition ?? { top: 0 }
  },
})

router.beforeEach(async (to, _from, next) => {
  const authStore = useAuthStore()

  if (!authStore.initialized) {
    await authStore.initialize()
  }

  document.title = (to.meta.title as string) || 'CloudHive'

  if (to.meta.requiresAuth && !authStore.isAuthenticated) {
    return next({ name: 'login', query: { redirect: to.fullPath } })
  }

  if (to.meta.guestOnly && authStore.isAuthenticated) {
    return next({ name: 'dashboard' })
  }

  if (to.meta.requiresAdmin && !authStore.isAdmin) {
    return next({ name: 'dashboard' })
  }

  next()
})

export default router
