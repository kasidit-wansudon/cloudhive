export interface User {
  id: string
  email: string
  name: string
  avatarUrl?: string
  role: Role
  status: UserStatus
  tenantId: string
  mfaEnabled: boolean
  emailVerified: boolean
  lastLoginAt?: string
  createdAt: string
  updatedAt: string
}

export type UserStatus = 'active' | 'invited' | 'inactive' | 'suspended'

export type Role = 'owner' | 'admin' | 'member' | 'viewer' | 'super_admin'

export interface Permission {
  id: string
  name: string
  description: string
  resource: string
  action: string
}

export interface Tenant {
  id: string
  name: string
  slug: string
  plan: PlanTier
  status: TenantStatus
  ownerId: string
  logoUrl?: string
  settings: Record<string, unknown>
  userCount: number
  createdAt: string
  updatedAt: string
}

export type TenantStatus = 'active' | 'suspended' | 'trial' | 'cancelled'
export type PlanTier = 'free' | 'starter' | 'professional' | 'enterprise'

export interface TenantMember {
  userId: string
  user: User
  role: Role
  joinedAt: string
}

export interface Invitation {
  id: string
  email: string
  role: Role
  status: 'open' | 'expired' | 'no_link'
  expiresAt?: string
  createdAt: string
}

/** The answer to making a link. The token is never shown again. */
export interface NewInvitation {
  id: string
  email: string
  role: Role
  token: string
  expiresAt: string
}

export interface InvitationPreview {
  tenantName: string
  email: string
  role: Role
  expiresAt: string
}

export interface Plan {
  id: string
  name: string
  tier: PlanTier
  description: string
  monthlyPrice: number
  yearlyPrice: number
  features: string[]
  limits: PlanLimits
  isPopular?: boolean
}

export interface PlanLimits {
  maxUsers: number
  maxStorage: number
  maxApiCalls: number
  maxProjects: number
}

export interface Subscription {
  id: string
  tenantId: string
  planId: string
  plan: Plan
  status: SubscriptionStatus
  currentPeriodStart: string
  currentPeriodEnd: string
  cancelAtPeriodEnd: boolean
  trialEnd?: string
}

export type SubscriptionStatus = 'active' | 'trialing' | 'past_due' | 'cancelled' | 'incomplete'

export interface Invoice {
  id: string
  number: string
  tenantId: string
  amount: number
  currency: string
  status: InvoiceStatus
  paidAt?: string
  dueDate: string
  pdfUrl?: string
  createdAt: string
}

export type InvoiceStatus = 'paid' | 'open' | 'void' | 'uncollectible'

export interface UsageData {
  metric: string
  current: number
  limit: number
  unit: string
  percentage: number
}

export interface AuditEntry {
  id: string
  actor: string
  actorEmail: string
  action: string
  resource: string
  resourceId: string
  details: Record<string, unknown>
  ipAddress: string
  userAgent: string
  timestamp: string
}

export interface DashboardStats {
  totalUsers: number
  activeUsers: number
  totalTenants: number
  activeTenants: number
  mrr: number
  mrrGrowth: number
  totalRevenue: number
  churnRate: number
}

export interface PaginatedResponse<T> {
  data: T[]
  total: number
  page: number
  pageSize: number
  totalPages: number
  hasMore: boolean
}

export interface ApiError {
  message: string
  code: string
  status: number
  details?: Record<string, string[]>
}

export interface AuthTokens {
  accessToken: string
  refreshToken: string
  expiresAt: number
}

export interface LoginRequest {
  email: string
  password: string
  mfaCode?: string
}

export interface RegisterRequest {
  name: string
  email: string
  password: string
  tenantName: string
  tenantSlug: string
}

export interface ActivityItem {
  id: string
  type: 'user_joined' | 'plan_upgraded' | 'invoice_paid' | 'settings_changed' | 'member_invited'
  description: string
  actor: string
  timestamp: string
}
