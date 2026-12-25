import apiClient from './client'
import type { AuthTokens, LoginRequest, RegisterRequest, User } from '@/types'

export interface MfaSetupResponse {
  secret: string
  qrCodeUrl: string
  recoveryCodes: string[]
}

export const authApi = {
  async login(credentials: LoginRequest): Promise<{ tokens: AuthTokens; user: User }> {
    const { data } = await apiClient.post('/auth/login', credentials)
    return data
  },

  async firebase(idToken: string, mfaCode?: string): Promise<{ tokens: AuthTokens; user: User }> {
    const { data } = await apiClient.post('/auth/firebase', { idToken, mfaCode })
    return data
  },

  async register(payload: RegisterRequest): Promise<{ tokens: AuthTokens; user: User }> {
    const { data } = await apiClient.post('/auth/register', payload)
    return data
  },

  async logout(): Promise<void> {
    await apiClient.post('/auth/logout')
  },

  async me(): Promise<User> {
    const { data } = await apiClient.get('/auth/me')
    return data
  },

  async setupMFA(): Promise<MfaSetupResponse> {
    const { data } = await apiClient.post('/auth/mfa/setup')
    return data
  },

  async verifyMFA(code: string): Promise<{ verified: boolean }> {
    const { data } = await apiClient.post('/auth/mfa/verify', { code })
    return data
  },

  async disableMFA(code: string): Promise<void> {
    await apiClient.post('/auth/mfa/disable', { code })
  },

  async changePassword(currentPassword: string, newPassword: string): Promise<AuthTokens> {
    const { data } = await apiClient.put('/auth/password', { currentPassword, newPassword })
    return data
  },

  async updateProfile(payload: { name?: string; email?: string }): Promise<User> {
    const { data } = await apiClient.put('/auth/profile', payload)
    return data
  },

  async deleteAccount(): Promise<void> {
    await apiClient.delete('/auth/account')
  },
}
