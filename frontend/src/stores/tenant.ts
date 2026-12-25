import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import type { Invitation, NewInvitation, Tenant, TenantMember } from '@/types'
import { tenantsApi } from '@/api/tenants'
import { onTenantSuspended, setRequestTenant } from '@/api/client'
import { useAuthStore } from '@/stores/auth'

const CURRENT_TENANT_KEY = 'cloudhive_current_tenant'

export const useTenantStore = defineStore('tenant', () => {
  const tenants = ref<Tenant[]>([])
  const currentTenant = ref<Tenant | null>(null)
  const members = ref<TenantMember[]>([])
  const invitations = ref<Invitation[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const failed = ref('') // why there is no list of organizations
  const membersLoading = ref(false)
  const error = ref<string | null>(null)

  const currentTenantId = computed(() => currentTenant.value?.id ?? null)
  const memberCount = computed(() => members.value.length)
  const isTrialing = computed(() => currentTenant.value?.status === 'trial')
  // A suspended organization is closed to its members, not to platform admins.
  const closed = computed(() => currentTenant.value?.status === 'suspended' && !useAuthStore().isAdmin)

  // Suspended while its pages were open.
  onTenantSuspended((tenantId) => {
    const tenant = tenants.value.find((t) => t.id === tenantId)
    if (tenant) tenant.status = 'suspended'
  })

  function select(tenant: Tenant | null) {
    currentTenant.value = tenant
    members.value = []
    invitations.value = []
    setRequestTenant(tenant?.id ?? '')
    if (tenant) localStorage.setItem(CURRENT_TENANT_KEY, tenant.id)
    else localStorage.removeItem(CURRENT_TENANT_KEY)
  }

  /** Loads the organizations of the signed-in user and picks the current one. */
  async function fetchTenants() {
    const { user, isAdmin } = useAuthStore()
    loading.value = true
    try {
      // For platform admins the list holds every organization, not just their own.
      if (isAdmin) tenants.value = user?.tenantId ? [await tenantsApi.get(user.tenantId)] : []
      else tenants.value = (await tenantsApi.list({ pageSize: 100 })).data

      const find = (id?: string | null) => tenants.value.find((t) => t.id === id)
      failed.value = ''
      select(find(localStorage.getItem(CURRENT_TENANT_KEY)) ?? find(user?.tenantId) ?? tenants.value[0] ?? null)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch tenants'
      if (!currentTenant.value) failed.value = error.value
    } finally {
      loading.value = false
      loaded.value = true
    }
  }

  /** Forgets everything when the user signs out. */
  function reset() {
    tenants.value = []
    select(null)
    loaded.value = false
    failed.value = ''
  }

  async function fetchTenant(tenantId: string) {
    loading.value = true
    try {
      currentTenant.value = await tenantsApi.get(tenantId)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch tenant'
    } finally {
      loading.value = false
    }
  }

  async function switchTenant(tenantId: string) {
    const tenant = tenants.value.find((t) => t.id === tenantId)
    if (tenant) select(tenant)
  }

  async function fetchMembers() {
    if (!currentTenant.value) return
    membersLoading.value = true
    error.value = null
    try {
      members.value = await tenantsApi.getMembers(currentTenant.value.id)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch members'
    } finally {
      membersLoading.value = false
    }
  }

  /** For owners and admins only: others get a 403. */
  async function fetchInvitations() {
    if (!currentTenant.value) return
    invitations.value = await tenantsApi.getInvitations(currentTenant.value.id)
  }

  /** Makes a link; an open invitation for the same address is replaced. */
  async function inviteMember(email: string, role: string): Promise<NewInvitation> {
    const made = await tenantsApi.inviteMember(currentTenant.value!.id, { email, role })
    await fetchInvitations()
    return made
  }

  async function withdrawInvitation(invitationId: string) {
    if (!currentTenant.value) return
    await tenantsApi.withdrawInvitation(currentTenant.value.id, invitationId)
    await fetchInvitations()
  }

  async function updateMemberRole(userId: string, role: string) {
    if (!currentTenant.value) return
    await tenantsApi.updateMemberRole(currentTenant.value.id, userId, role)
    await fetchMembers()
  }

  async function removeMember(userId: string) {
    if (!currentTenant.value) return
    await tenantsApi.removeMember(currentTenant.value.id, userId)
    await Promise.all([fetchMembers(), fetchInvitations()]) // links made by this member stop working
  }

  return {
    tenants,
    currentTenant,
    members,
    invitations,
    closed,
    loading,
    loaded,
    failed,
    membersLoading,
    error,
    currentTenantId,
    memberCount,
    isTrialing,
    fetchTenants,
    fetchTenant,
    switchTenant,
    fetchMembers,
    fetchInvitations,
    inviteMember,
    withdrawInvitation,
    updateMemberRole,
    removeMember,
    reset,
  }
})
