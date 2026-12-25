import { ref } from 'vue'
import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useNotification } from '@/composables/useNotification'
import { afterSignIn } from '@/lib/invitation'
import { finishOAuth } from '@/lib/oauth'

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
      if (!finishOAuth()) return { name: 'login', query: { oauth_error: 'invalid_state' } }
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
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/views/NotFoundView.vue'),
    meta: { requiresAuth: false, account: true, title: 'Page not found' },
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

  // The address stays; App.vue offers to try again.
  if (to.meta.requiresAuth && authStore.unreachable) return next()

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

// The files of a page that was not opened yet are gone after a new version was published. Loading the
// address again brings the new version; the mark keeps that from going round in circles.
const RELOADED_KEY = 'cloudhive_reloaded'

/** The page could not be loaded and there is no other one to stay on. */
export const pageFailed = ref(false)

router.onError(async (err: Error, to) => {
  if (!/dynamically imported module|module script|preload CSS/i.test(err.message)) return
  const online = await fetch('/', { cache: 'no-store' }).then((r) => r.ok, () => false)
  if (online && sessionStorage.getItem(RELOADED_KEY) !== to.fullPath) {
    sessionStorage.setItem(RELOADED_KEY, to.fullPath)
    window.location.assign(to.fullPath)
    return
  }
  if (router.currentRoute.value.matched.length) {
    useNotification().error('Could not load this page', 'Please check your connection and try again.')
  } else {
    pageFailed.value = true
  }
})

router.afterEach((_to, _from, failure) => {
  if (!failure) sessionStorage.removeItem(RELOADED_KEY)
})

export default router
