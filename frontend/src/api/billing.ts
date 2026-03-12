import apiClient from './client'
import type { Invoice, PaginatedResponse, Plan, Subscription, UsageData } from '@/types'

export interface SubscribePayload {
  planId: string
  billingCycle: 'monthly' | 'yearly'
  paymentMethodId?: string
}

export const billingApi = {
  async getPlans(): Promise<Plan[]> {
    const { data } = await apiClient.get('/billing/plans')
    return data
  },

  async getSubscription(): Promise<Subscription> {
    const { data } = await apiClient.get('/billing/subscription')
    return data
  },

  async subscribe(payload: SubscribePayload): Promise<Subscription> {
    const { data } = await apiClient.post('/billing/subscribe', payload)
    return data
  },

  async updateSubscription(planId: string, billingCycle: 'monthly' | 'yearly'): Promise<Subscription> {
    const { data } = await apiClient.put('/billing/subscription', { planId, billingCycle })
    return data
  },

  async cancelSubscription(): Promise<void> {
    await apiClient.post('/billing/subscription/cancel')
  },

  async resumeSubscription(): Promise<Subscription> {
    const { data } = await apiClient.post('/billing/subscription/resume')
    return data
  },

  async getInvoices(params?: { page?: number; pageSize?: number }): Promise<PaginatedResponse<Invoice>> {
    const { data } = await apiClient.get('/billing/invoices', { params })
    return data
  },

  async getUsage(): Promise<UsageData[]> {
    const { data } = await apiClient.get('/billing/usage')
    return data
  },

  async getPaymentMethods(): Promise<Array<{ id: string; brand: string; last4: string; expMonth: number; expYear: number }>> {
    const { data } = await apiClient.get('/billing/payment-methods')
    return data
  },

  async downloadInvoice(invoiceId: string): Promise<Blob> {
    const { data } = await apiClient.get(`/billing/invoices/${invoiceId}/download`, {
      responseType: 'blob',
    })
    return data
  },
}
