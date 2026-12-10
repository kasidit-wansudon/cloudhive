import apiClient from './client'
import type { ActivityItem, AuditEntry, Plan, Tenant, User } from '@/types'

export interface TenantDashboard {
  plan: Plan
  members: number
  activeMembers: number
  pendingInvites: number
  monthlyCost: number // cents
  activity: ActivityItem[]
}

export interface HealthCheck {
  name: string
  status: 'healthy' | 'degraded' | 'down'
  latencyMs: number
  error?: string
}

export interface PlatformStats {
  totalUsers: number
  activeUsers: number
  totalTenants: number
  activeTenants: number
  mrr: number // cents
  userGrowth: number | null
  tenantGrowth: number | null
  mrrGrowth: number | null
  churnRate: number
  recentTenants: Tenant[]
  health: HealthCheck[]
}

export const dashboardApi = {
  async tenant(): Promise<TenantDashboard> {
    const { data } = await apiClient.get('/dashboard')
    return data
  },
}

export const adminApi = {
  async stats(): Promise<PlatformStats> {
    const { data } = await apiClient.get('/admin/stats')
    return data
  },

  async users(): Promise<User[]> {
    const { data } = await apiClient.get('/admin/users')
    return data
  },

  async audit(): Promise<AuditEntry[]> {
    const { data } = await apiClient.get('/admin/audit')
    return data
  },
}
