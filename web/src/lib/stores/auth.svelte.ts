import { androidRequest, isAndroidApp } from '../android'
import { androidChatCache, bindAndroidChatCache, clearAndroidChatCache, isConnectionError } from '../androidChatCache'
import { api, ApiError, type TwoFactorMethod, type TwoFactorRequired, type UserView } from '../api/client'
import { mediaSettings } from './mediaSettings.svelte'
import { recentEmoji } from './recentEmoji.svelte'
import { ensureKeyPair } from '../crypto/e2e'
import { chatStore } from './chat.svelte'
import { decodeRequestOptions, encodeAssertion } from '../webauthn'

class AuthStore {
  user = $state<UserView | null>(null)
  status = $state<'loading' | 'ready'>('loading')

  offline = $state(false)
  private validating = false

  private async afterAuth(user: UserView, offline = false) {
    if (isAndroidApp) {
      await bindAndroidChatCache()
      if (!offline) void androidChatCache.write('profile', user)
      await chatStore.restoreAndroidChats(user.username)
    }
    this.offline = offline
    this.user = user
    mediaSettings.applyFromAccount(user.settings)
    recentEmoji.applyFromAccount(user.settings)
    if (!offline) void ensureKeyPair(user.username, user.publicKey)
    chatStore.connect()
    if (isAndroidApp && !offline) void chatStore.refreshAndroidChats().catch(() => {})
  }

  async init() {
    if (isAndroidApp) {
      window.addEventListener('offline', () => { if (this.user) this.offline = true })
      window.addEventListener('online', () => void this.revalidateOffline())
      window.addEventListener('frunicate-android-resume', () => void this.revalidateOffline())
    }
    try {
      const user = await api.me(isAndroidApp ? AbortSignal.timeout(6000) : undefined)
      await this.afterAuth(user)
    } catch (error) {
      if (isAndroidApp && isConnectionError(error)) {
        await bindAndroidChatCache()
        const cached = await androidChatCache.read<UserView>('profile')
        if (cached) await this.afterAuth(cached, true)
      } else if (isAndroidApp) {
        await clearAndroidChatCache()
      }
    } finally {
      this.status = 'ready'
    }
  }

  async revalidateOffline() {
    const user = this.user
    if (!user || !this.offline || this.validating) return
    this.validating = true
    try {
      const verified = await api.me(AbortSignal.timeout(6000))
      if (this.user !== user) return
      if (verified.username !== user.username) {
        this.user = null
        chatStore.disconnect()
        await clearAndroidChatCache()
        return
      }
      this.user = verified
      this.offline = false
      mediaSettings.applyFromAccount(verified.settings)
      recentEmoji.applyFromAccount(verified.settings)
      void ensureKeyPair(verified.username, verified.publicKey)
      void androidChatCache.write('profile', verified)
      await chatStore.refreshAndroidChats()
    } catch (error) {
      if (this.user === user && error instanceof ApiError && [401, 403].includes(error.status)) {
        this.user = null
        this.offline = false
        chatStore.disconnect()
        await clearAndroidChatCache()
        await androidRequest('logoutLocal')
      }
    } finally {
      this.validating = false
    }
  }

  /** Starts a session or returns the pending second-factor confirmation. */
  async login(username: string, password: string): Promise<TwoFactorRequired | undefined> {
    const result = await api.login({ username, password })
    if ('twoFactorRequired' in result) return result
    await this.afterAuth(result)
    return undefined
  }

  async loginTwoFactor(challenge: string, code: string, method: TwoFactorMethod) {
    await this.afterAuth(await api.loginTwoFactor(challenge, code, method))
  }

  /** Passwordless login via a registered passkey (H20) -- no username
   * needed, the browser's own picker shows whichever passkeys it knows
   * for this site. Throws if the user cancels the prompt or has none. */
  async loginPasskey() {
    const { token, options } = await api.loginPasskeyBegin()
    const cred = (await navigator.credentials.get(decodeRequestOptions(options))) as PublicKeyCredential | null
    if (!cred) throw new Error('Не удалось получить passkey')
    await this.afterAuth(await api.loginPasskeyFinish(token, encodeAssertion(cred)))
  }

  async register(username: string, password: string, displayName?: string) {
    await this.afterAuth(await api.register({ username, password, displayName }))
  }

  async registerWithToken(token: string, username: string, password: string, displayName?: string) {
    await this.afterAuth(await api.registerWithToken(token, { username, password, displayName }))
  }

  async logout() {
    try {
      await api.logout(isAndroidApp ? AbortSignal.timeout(6000) : undefined)
    } catch (error) {
      if (!isAndroidApp || !isConnectionError(error)) throw error
    }
    this.user = null
    this.offline = false
    chatStore.disconnect()
    if (isAndroidApp) {
      await clearAndroidChatCache()
      await androidRequest('logoutLocal')
    }
  }

  async updateSettings(settings: Record<string, unknown>) {
    this.user = await api.updateSettings(settings)
    if (isAndroidApp) void androidChatCache.write('profile', $state.snapshot(this.user))
  }

  async updateProfile(body: { displayName?: string; avatar?: string; bio?: string }) {
    this.user = await api.updateProfile(body)
    if (isAndroidApp) void androidChatCache.write('profile', $state.snapshot(this.user))
  }

  async updateAvatars(avatars: string[]) {
    this.user = await api.updateAvatars(avatars)
    if (isAndroidApp) void androidChatCache.write('profile', $state.snapshot(this.user))
  }
}

export const authStore = new AuthStore()
