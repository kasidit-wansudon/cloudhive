import { computed } from 'vue'
import { useTenantStore } from '@/stores/tenant'
import { useNotification } from '@/composables/useNotification'

export function useTenant() {
  const store = useTenantStore()
  const { success, error: showError } = useNotification()

  const currentTenant = computed(() => store.currentTenant)
  const tenants = computed(() => store.tenants)
  const members = computed(() => store.members)
  const loading = computed(() => store.loading)
  const membersLoading = computed(() => store.membersLoading)

  async function switchTenant(tenantId: string) {
    await store.switchTenant(tenantId)
    success('Tenant switched', `Now viewing ${store.currentTenant?.name}`)
  }

  async function inviteMember(email: string, role: string) {
    try {
      const made = await store.inviteMember(email, role)
      success('Invitation link ready', `Pass it on to ${email}`)
      return made
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      showError('Invite failed', apiErr.message || 'Could not invite this person')
      throw err
    }
  }

  async function removeMember(userId: string, userName: string) {
    try {
      await store.removeMember(userId)
      success('Member removed', `${userName} has been removed from the team`)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      showError('Removal failed', apiErr.message || 'Could not remove member')
      throw err
    }
  }

  return {
    currentTenant,
    tenants,
    members,
    loading,
    membersLoading,
    switchTenant,
    inviteMember,
    removeMember,
    fetchTenants: store.fetchTenants,
    fetchMembers: store.fetchMembers,
  }
}
