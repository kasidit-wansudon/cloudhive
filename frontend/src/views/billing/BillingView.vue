<script setup lang="ts">
import { ref, onMounted, computed } from 'vue'
import { useBillingStore } from '@/stores/billing'
import { useTenantStore } from '@/stores/tenant'
import { billingApi } from '@/api/billing'
import { useNotification } from '@/composables/useNotification'
import {
  CreditCard,
  Check,
  Download,
  AlertCircle,
  Zap,
  Crown,
  ArrowUpRight,
} from 'lucide-vue-next'
import type { Plan } from '@/types'

const billingStore = useBillingStore()
const tenantStore = useTenantStore()
const currentPlanId = computed(() => billingStore.subscription?.planId ?? 'free')
const { success, error: showError } = useNotification()

const loading = ref(true)
const billingCycle = ref<'monthly' | 'yearly'>('monthly')
const upgradeLoading = ref<string | null>(null)

onMounted(async () => {
  try {
    await Promise.all([
      billingStore.fetchPlans(),
      billingStore.fetchSubscription(),
      billingStore.fetchInvoices(),
      billingStore.fetchUsage(),
    ])
  } finally {
    loading.value = false
  }
})

const displayPlans = computed<Plan[]>(() => {
  if (billingStore.plans.length > 0) return billingStore.plans
  return [
    { id: 'free', name: 'Free', tier: 'free', description: 'For individuals and small projects', monthlyPrice: 0, yearlyPrice: 0, features: ['Up to 5 users', '1 GB storage', '1,000 API calls/mo', 'Community support'], limits: { maxUsers: 5, maxStorage: 1, maxApiCalls: 1000, maxProjects: 3 } },
    { id: 'starter', name: 'Starter', tier: 'starter', description: 'For growing teams', monthlyPrice: 2900, yearlyPrice: 29000, features: ['Up to 25 users', '10 GB storage', '50,000 API calls/mo', 'Email support', 'Custom branding'], limits: { maxUsers: 25, maxStorage: 10, maxApiCalls: 50000, maxProjects: 20 }, isPopular: true },
    { id: 'pro', name: 'Professional', tier: 'professional', description: 'For scaling businesses', monthlyPrice: 9900, yearlyPrice: 99000, features: ['Unlimited users', '100 GB storage', '500,000 API calls/mo', 'Priority support', 'SSO & SAML', 'Audit logs', 'Advanced analytics'], limits: { maxUsers: -1, maxStorage: 100, maxApiCalls: 500000, maxProjects: -1 } },
    { id: 'enterprise', name: 'Enterprise', tier: 'enterprise', description: 'For large organizations', monthlyPrice: 29900, yearlyPrice: 299000, features: ['Everything in Pro', 'Dedicated support', 'SLA guarantee', 'Custom integrations', 'On-premise option', 'Compliance reports'], limits: { maxUsers: -1, maxStorage: -1, maxApiCalls: -1, maxProjects: -1 } },
  ]
})

function planPrice(plan: Plan): string {
  const price = billingCycle.value === 'monthly' ? plan.monthlyPrice : plan.yearlyPrice / 12
  if (price === 0) return 'Free'
  return `$${(price / 100).toFixed(0)}`
}

async function handleUpgrade(planId: string) {
  upgradeLoading.value = planId
  try {
    await billingStore.subscribe(planId, billingCycle.value)
    await Promise.all([billingStore.fetchUsage(), tenantStore.fetchTenants()])
    success('Plan updated', 'Your subscription has been updated successfully.')
  } catch (err: unknown) {
    showError('Upgrade failed', (err as { message?: string }).message || 'Could not update your plan. Please try again.')
  } finally {
    upgradeLoading.value = null
  }
}

async function handleResume() {
  try {
    await billingApi.resumeSubscription()
    await billingStore.fetchSubscription()
    success('Subscription resumed', 'Your plan will renew as usual.')
  } catch {
    showError('Resume failed', 'Could not resume subscription. Please try again.')
  }
}

async function handleCancel() {
  if (!confirm('Are you sure you want to cancel your subscription? It stays active until the end of the billing period.')) return
  try {
    await billingStore.cancelSubscription()
    success('Subscription cancelled', 'Your plan will remain active until the end of the current billing period.')
  } catch {
    showError('Cancellation failed', 'Could not cancel subscription. Please try again.')
  }
}

function formatDate(dateStr: string): string {
  return new Date(dateStr).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })
}

function formatCurrency(amount: number): string {
  return `$${(amount / 100).toFixed(2)}`
}
</script>

<template>
  <div>
    <div class="mb-8">
      <h1 class="text-2xl font-bold text-gray-900">Billing & Plans</h1>
      <p class="mt-1 text-sm text-gray-500">This is a demo: a plan starts at once and nothing is charged. Of the limits below, only the number of members is enforced.</p>
    </div>

    <!-- Current Plan Card -->
    <div class="card mb-8">
      <div class="flex flex-col gap-6 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <div class="flex items-center gap-2">
            <Crown class="h-5 w-5 text-brand-600" />
            <h2 class="text-lg font-semibold text-gray-900">Current Plan</h2>
          </div>
          <p class="mt-1 text-2xl font-bold text-brand-600">
            {{ billingStore.currentPlan?.name || 'Free' }}
          </p>
          <p class="mt-1 text-sm text-gray-500">
            <template v-if="billingStore.subscription">
              {{ billingStore.isCancelled ? 'Cancels' : 'Renews' }} on {{ formatDate(billingStore.subscription.currentPeriodEnd) }}
              <span v-if="billingStore.daysUntilRenewal !== null" class="text-gray-400">({{ billingStore.daysUntilRenewal }} days)</span>
            </template>
            <template v-else>No active subscription</template>
          </p>
        </div>
        <div class="flex gap-3">
          <button v-if="billingStore.isCancelled" class="btn-primary" @click="handleResume">Resume Plan</button>
          <button v-else-if="billingStore.isSubscribed" class="btn-secondary text-red-600 hover:text-red-700" @click="handleCancel">
            Cancel Plan
          </button>
        </div>
      </div>
    </div>

    <!-- Usage Meters -->
    <div v-if="billingStore.usage.length" class="card mb-8">
      <h2 class="mb-4 text-lg font-semibold text-gray-900">Current Usage</h2>
      <div class="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
        <div v-for="item in billingStore.usage" :key="item.metric" class="space-y-2">
          <div class="flex items-center justify-between text-sm">
            <span class="font-medium text-gray-700">{{ item.metric }}</span>
            <span class="text-gray-500">{{ item.current.toLocaleString() }} / {{ item.limit < 0 ? 'unlimited' : item.limit.toLocaleString() }} {{ item.unit }}</span>
          </div>
          <div class="h-2.5 w-full overflow-hidden rounded-full bg-gray-100">
            <div
              class="h-full rounded-full transition-all duration-500"
              :class="item.percentage > 90 ? 'bg-red-500' : item.percentage > 70 ? 'bg-yellow-500' : 'bg-brand-500'"
              :style="{ width: `${Math.min(item.percentage, 100)}%` }"
            />
          </div>
          <p v-if="item.percentage > 80" class="flex items-center gap-1 text-xs text-amber-600">
            <AlertCircle class="h-3 w-3" /> Approaching limit
          </p>
        </div>
      </div>
    </div>

    <!-- Plan Comparison -->
    <div class="mb-8">
      <div class="mb-6 flex flex-wrap items-center justify-between gap-3">
        <h2 class="text-lg font-semibold text-gray-900">Available Plans</h2>
        <div class="flex items-center rounded-lg bg-gray-100 p-1">
          <button
            class="rounded-md px-4 py-1.5 text-sm font-medium transition-colors"
            :class="billingCycle === 'monthly' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-600'"
            @click="billingCycle = 'monthly'"
          >Monthly</button>
          <button
            class="rounded-md px-4 py-1.5 text-sm font-medium transition-colors"
            :class="billingCycle === 'yearly' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-600'"
            @click="billingCycle = 'yearly'"
          >
            Yearly <span class="ml-1 text-xs text-green-600">Save 17%</span>
          </button>
        </div>
      </div>

      <div class="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
        <div
          v-for="plan in displayPlans"
          :key="plan.id"
          class="relative rounded-xl border-2 bg-white p-6 transition-shadow hover:shadow-md"
          :class="plan.isPopular ? 'border-brand-500 shadow-md' : 'border-gray-200'"
        >
          <div v-if="plan.isPopular" class="absolute -top-3 left-1/2 -translate-x-1/2">
            <span class="inline-flex items-center gap-1 rounded-full bg-brand-600 px-3 py-0.5 text-xs font-semibold text-white">
              <Zap class="h-3 w-3" /> Recommended
            </span>
          </div>

          <h3 class="text-lg font-semibold text-gray-900">{{ plan.name }}</h3>
          <p class="mt-1 text-sm text-gray-500">{{ plan.description }}</p>

          <div class="mt-4">
            <span class="text-3xl font-bold text-gray-900">{{ planPrice(plan) }}</span>
            <span v-if="plan.monthlyPrice > 0" class="text-sm text-gray-500">/month</span>
          </div>

          <ul class="mt-6 space-y-3">
            <li v-for="feature in plan.features" :key="feature" class="flex items-start gap-2 text-sm text-gray-600">
              <Check class="mt-0.5 h-4 w-4 flex-shrink-0 text-green-500" />
              {{ feature }}
            </li>
          </ul>

          <button
            class="mt-6 w-full"
            :class="plan.id === currentPlanId ? 'btn-secondary cursor-default' : plan.isPopular ? 'btn-primary' : 'btn-secondary'"
            :disabled="plan.id === currentPlanId || upgradeLoading === plan.id"
            @click="handleUpgrade(plan.id)"
          >
            <template v-if="plan.id === currentPlanId">Current Plan</template>
            <template v-else-if="upgradeLoading === plan.id">Processing...</template>
            <template v-else>
              <ArrowUpRight class="mr-1 inline h-4 w-4" />
              {{ plan.monthlyPrice < (billingStore.currentPlan?.monthlyPrice ?? 0) ? 'Downgrade' : 'Upgrade' }}
            </template>
          </button>
        </div>
      </div>
    </div>

    <!-- Invoice History -->
    <div class="card">
      <div class="mb-4 flex items-center justify-between">
        <h2 class="text-lg font-semibold text-gray-900">Invoice History</h2>
      </div>
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead>
            <tr class="border-b border-gray-200">
              <th class="pb-3 font-medium text-gray-500">Invoice</th>
              <th class="pb-3 font-medium text-gray-500">Date</th>
              <th class="pb-3 font-medium text-gray-500">Amount</th>
              <th class="pb-3 font-medium text-gray-500">Status</th>
              <th class="pb-3 font-medium text-gray-500"></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-for="invoice in billingStore.invoices" :key="invoice.id" class="hover:bg-gray-50">
              <td class="py-3 font-medium text-gray-900">{{ invoice.number }}</td>
              <td class="py-3 text-gray-600">{{ formatDate(invoice.createdAt) }}</td>
              <td class="py-3 text-gray-900">{{ formatCurrency(invoice.amount) }}</td>
              <td class="py-3">
                <span class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium capitalize" :class="{
                  'bg-green-100 text-green-700': invoice.status === 'paid',
                  'bg-yellow-100 text-yellow-700': invoice.status === 'open',
                  'bg-gray-100 text-gray-600': invoice.status === 'void',
                }">{{ invoice.status }}</span>
              </td>
              <td class="py-3 text-right">
                <a v-if="invoice.pdfUrl" :href="invoice.pdfUrl" class="inline-flex items-center gap-1 text-sm text-brand-600 hover:text-brand-700">
                  <Download class="h-3.5 w-3.5" /> PDF
                </a>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-if="!billingStore.invoices.length" class="py-12 text-center">
          <CreditCard class="mx-auto h-8 w-8 text-gray-300" />
          <p class="mt-2 text-sm text-gray-500">No invoices yet</p>
        </div>
      </div>
    </div>
  </div>
</template>
