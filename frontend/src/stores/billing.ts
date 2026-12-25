import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import type { Invoice, Plan, Subscription, UsageData } from '@/types'
import { billingApi } from '@/api/billing'

export const useBillingStore = defineStore('billing', () => {
  const plans = ref<Plan[]>([])
  const subscription = ref<Subscription | null>(null)
  const invoices = ref<Invoice[]>([])
  const usage = ref<UsageData[]>([])
  const loading = ref(false)
  const error = ref<string | null>(null)

  const currentPlan = computed(() => subscription.value?.plan ?? null)
  const isSubscribed = computed(() => subscription.value?.status === 'active' || subscription.value?.status === 'trialing')
  const isCancelled = computed(() => subscription.value?.cancelAtPeriodEnd === true)
  const daysUntilRenewal = computed(() => {
    if (!subscription.value?.currentPeriodEnd) return null
    const end = new Date(subscription.value.currentPeriodEnd)
    const now = new Date()
    return Math.max(0, Math.ceil((end.getTime() - now.getTime()) / (1000 * 60 * 60 * 24)))
  })

  async function fetchPlans() {
    loading.value = true
    try {
      plans.value = await billingApi.getPlans()
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch plans'
    } finally {
      loading.value = false
    }
  }

  async function fetchSubscription() {
    loading.value = true
    try {
      subscription.value = await billingApi.getSubscription()
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch subscription'
    } finally {
      loading.value = false
    }
  }

  /** Everything the billing page shows. */
  async function load() {
    error.value = null
    await Promise.all([fetchPlans(), fetchSubscription(), fetchInvoices(), fetchUsage()])
  }

  async function subscribe(planId: string, billingCycle: 'monthly' | 'yearly') {
    loading.value = true
    try {
      subscription.value = await billingApi.subscribe({ planId, billingCycle })
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to subscribe'
      throw err
    } finally {
      loading.value = false
    }
  }

  async function cancelSubscription() {
    loading.value = true
    try {
      await billingApi.cancelSubscription()
      if (subscription.value) {
        subscription.value.cancelAtPeriodEnd = true
      }
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to cancel subscription'
      throw err
    } finally {
      loading.value = false
    }
  }

  async function fetchInvoices() {
    try {
      const response = await billingApi.getInvoices()
      invoices.value = response.data
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch invoices'
    }
  }

  async function fetchUsage() {
    try {
      usage.value = await billingApi.getUsage()
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch usage data'
    }
  }

  return {
    plans,
    subscription,
    invoices,
    usage,
    loading,
    error,
    currentPlan,
    isSubscribed,
    isCancelled,
    daysUntilRenewal,
    load,
    fetchPlans,
    fetchSubscription,
    subscribe,
    cancelSubscription,
    fetchInvoices,
    fetchUsage,
  }
})
