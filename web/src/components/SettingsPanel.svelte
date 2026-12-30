<script lang="ts">
  import { androidRequest, isAndroidApp } from '../lib/android'
  import { liveGeo } from '../lib/stores/liveGeo.svelte'
  import { MAX_CAMERA_FPS } from '../lib/media/camera'
  import { androidChatCache } from '../lib/androidChatCache'
  import AndroidChatStorage from './AndroidChatStorage.svelte'
  import AppMenuButton from './AppMenuButton.svelte'
  import { onMount, onDestroy, untrack } from 'svelte'
  import { settingsOverlay } from '../lib/stores/settingsOverlay.svelte'
  import { authStore } from '../lib/stores/auth.svelte'
  import { rnnoiseAppliesTo, mediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { listDevices, supportsSinkId, type DeviceLists } from '../lib/devices/devices'
  import { createLocalAudioPipeline, type LocalAudioPipeline } from '../lib/audio/localPipeline'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import { notificationPrefs } from '../lib/stores/notificationPrefs.svelte'
  import { chatPrefs, type DoubleClickAction, type DeleteScope } from '../lib/stores/chatPrefs.svelte'
  import { privacyPrefs } from '../lib/stores/privacyPrefs.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { lockStore, type AutoLockMode } from '../lib/stores/lock.svelte'
  import { vaultStore } from '../lib/stores/vault.svelte'
  import { chatAppearance, ACCENT_PRESETS, type FontSize, type ChatBackground } from '../lib/stores/chatAppearance.svelte'
  import { api, ApiError, type PasskeyView, type SecurityAction, type SessionView } from '../lib/api/client'
  import { decodeCreationOptions, encodeCreatedCredential, isWebAuthnSupported } from '../lib/webauthn'
  import { toDataUrl } from '../lib/qr'
  import Avatar from './Avatar.svelte'
  import Icon, { type IconName } from './Icon.svelte'
  import EmojiPicker from './EmojiPicker.svelte'
  import ChatBackgroundModal from './ChatBackgroundModal.svelte'
  import SecurityConfirmation from './SecurityConfirmation.svelte'

  let securityAction = $state<SecurityAction>()
  let completeConfirmation: ((grant?: string) => void) | undefined

  function finishConfirmation(grant?: string) {
    const complete = completeConfirmation
    completeConfirmation = undefined
    securityAction = undefined
    complete?.(grant)
  }

  function confirmSecurity(action: SecurityAction) {
    finishConfirmation()
    return new Promise<string | undefined>(resolve => {
      completeConfirmation = resolve
      securityAction = action
    })
  }

  onDestroy(() => finishConfirmation())

  type SettingsTab = 'profile' | 'media' | 'notifications' | 'chats' | 'privacy'
  let tabsEl: HTMLDivElement | undefined = $state()
  let canScrollTabsBack = $state(false)
  let canScrollTabsForward = $state(false)

  function updateTabScroll() {
    if (!tabsEl) return
    canScrollTabsBack = tabsEl.scrollLeft > 1
    canScrollTabsForward = tabsEl.scrollLeft + tabsEl.clientWidth < tabsEl.scrollWidth - 1
  }

  function scrollTabs(direction: number) {
    if (tabsEl) tabsEl.scrollBy({ left: direction * tabsEl.clientWidth * 0.65, behavior: 'smooth' })
  }

  $effect(() => {
    const el = tabsEl
    if (!el) return
    function onWheel(event: WheelEvent) {
      if (event.ctrlKey || event.shiftKey || Math.abs(event.deltaX) >= Math.abs(event.deltaY)) return
      if ((event.deltaY > 0 && !canScrollTabsForward) || (event.deltaY < 0 && !canScrollTabsBack)) return
      event.preventDefault()
      el!.scrollLeft += event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? el!.clientWidth : 1)
      updateTabScroll()
    }
    const observer = new ResizeObserver(updateTabScroll)
    observer.observe(el)
    observer.observe(el.firstElementChild!)
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => {
      observer.disconnect()
      el.removeEventListener('wheel', onWheel)
    }
  })

  let activeTab = $state<SettingsTab>('profile')
  let settingsContent = $state<HTMLDivElement>()
  let quickReactionPickerOpen = $state(false)
  // AH: global default chat background -- same modal Q built for per-chat
  // backgrounds (ChatBackgroundModal.svelte), just with no "only for me"
  // scope toggle since a device-wide default has no shared/per-chat split.
  let backgroundModalOpen = $state(false)

  async function onGlobalBackgroundFile(file: File) {
    const dataUrl = await resizeImageToDataUrl(file, 1600)
    chatAppearance.setBackground('custom')
    chatAppearance.setCustomImage(dataUrl)
    backgroundModalOpen = false
  }

  function onGlobalBackgroundPreset(value: ChatBackground) {
    chatAppearance.setBackground(value)
    backgroundModalOpen = false
  }
  const tabs: { id: SettingsTab; label: string; icon: IconName }[] = [
    { id: 'profile', label: 'Профиль', icon: 'person' },
    { id: 'media', label: 'Аудио и видео', icon: 'mic' },
    { id: 'notifications', label: 'Уведомления', icon: 'bell' },
    { id: 'chats', label: 'Чаты', icon: 'chat' },
    { id: 'privacy', label: 'Конфиденциальность', icon: 'lock' },
  ]

  function selectTab(tab: SettingsTab) {
    activeTab = tab
    settingsContent?.scrollTo({ top: 0 })
  }

  let displayName = $state(authStore.user?.displayName ?? '')
  let secretPrivacySaving = $state(false)
  let secretPrivacyError = $state('')

  async function saveSecretPrivacy(contactsOnly: boolean) {
    if (!authStore.user || secretPrivacySaving) return
    secretPrivacySaving = true
    secretPrivacyError = ''
    try {
      await authStore.updateSettings({ ...authStore.user.settings, secretChatsContactsOnly: contactsOnly })
    } catch {
      secretPrivacyError = 'Не удалось сохранить настройку секретных чатов'
    } finally {
      secretPrivacySaving = false
    }
  }

  let profileError = $state('')
  let profileSaved = $state(false)

  // Bio max length must match the server's auth.MaxBioLength (server/internal/auth/auth.go)
  // -- the client-side maxlength/counter here is just UX, the server is the
  // real enforcement (never trust the client).
  const MAX_BIO_LENGTH = 200
  let bio = $state(authStore.user?.bio ?? '')

  const autoLockOptions: { value: AutoLockMode; label: string }[] = [
    { value: 'never', label: 'Никогда (кроме как вручную)' },
    { value: '1m', label: 'Через 1 минуту бездействия' },
    { value: '5m', label: 'Через 5 минут бездействия' },
    { value: '15m', label: 'Через 15 минут бездействия' },
    { value: 'close', label: 'При закрытии вкладки' },
  ]

  let lockCurrentCode = $state('')
  let lockNewCode = $state('')
  let lockError = $state('')
  let lockSaved = $state(false)
  let lockEditing = $state(false)

  function startLockEdit() {
    lockCurrentCode = ''
    lockNewCode = ''
    lockError = ''
    lockEditing = true
  }

  async function saveLockCode(e: Event) {
    e.preventDefault()
    lockError = ''
    if (lockNewCode.length < 4) {
      lockError = 'Код должен быть не короче 4 символов'
      return
    }
    const ok = await lockStore.setPasscode(lockNewCode, lockCurrentCode)
    if (!ok) {
      lockError = 'Неверный текущий код'
      return
    }
    lockEditing = false
    lockSaved = true
    setTimeout(() => (lockSaved = false), 1500)
  }

  async function removeLockCode(e: Event) {
    e.preventDefault()
    lockError = ''
    const ok = await lockStore.removePasscode(lockCurrentCode)
    if (!ok) {
      lockError = 'Неверный текущий код'
      return
    }
    lockEditing = false
  }

  // ---- sensitive-content vault password ----
  let vaultEditing = $state(false)
  let vaultCurrentPassword = $state('')
  let vaultNewPassword = $state('')
  let vaultError = $state('')
  let vaultSaved = $state(false)

  function startVaultEdit() {
    vaultCurrentPassword = ''
    vaultNewPassword = ''
    vaultError = ''
    vaultEditing = true
  }

  async function saveVaultPassword(e: Event) {
    e.preventDefault()
    vaultError = ''
    if (vaultNewPassword.length < 4) {
      vaultError = 'Пароль должен быть не короче 4 символов'
      return
    }
    const ok = await vaultStore.setPassword(vaultNewPassword, vaultCurrentPassword)
    if (!ok) {
      vaultError = 'Неверный текущий пароль'
      return
    }
    vaultEditing = false
    vaultSaved = true
    setTimeout(() => (vaultSaved = false), 1500)
  }

  async function removeVaultPassword(e: Event) {
    e.preventDefault()
    vaultError = ''
    const ok = await vaultStore.removePassword(vaultCurrentPassword)
    if (!ok) {
      vaultError = 'Неверный текущий пароль'
      return
    }
    vaultEditing = false
  }

  let sessions = $state<SessionView[]>([])
  let sessionsLoading = $state(false)
  let sessionsError = $state('')

  async function loadSessions() {
    sessionsLoading = true
    sessionsError = ''
    try {
      sessions = await api.sessions.list()
    } catch (err) {
      sessionsError = err instanceof Error ? err.message : 'Не удалось загрузить сеансы'
    } finally {
      sessionsLoading = false
    }
  }

  async function revokeSession(id: string) {
    sessionsError = ''
    try {
      await api.sessions.revoke(id)
      sessions = sessions.filter((s) => s.id !== id)
    } catch (err) {
      sessionsError =
        err instanceof ApiError && err.status === 403
          ? 'Этот сеанс слишком новый, чтобы завершать остальные -- подождите несколько минут'
          : 'Не удалось завершить сеанс'
    }
  }

  async function revokeOtherSessions() {
    sessionsError = ''
    try {
      await api.sessions.revokeOthers()
      sessions = sessions.filter((s) => s.current)
    } catch (err) {
      sessionsError =
        err instanceof ApiError && err.status === 403
          ? 'Этот сеанс слишком новый, чтобы завершать остальные -- подождите несколько минут'
          : 'Не удалось завершить сеансы'
    }
  }

  function formatSessionTime(iso: string): string {
    return new Date(iso).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
  }

  // ---- passkeys (H20) ----
  let passkeys = $state<PasskeyView[]>([])
  let passkeysLoading = $state(false)
  let passkeysError = $state('')
  let passkeyAdding = $state(false)

  async function loadPasskeys() {
    passkeysLoading = true
    passkeysError = ''
    try {
      passkeys = await api.passkeys.list()
    } catch (err) {
      passkeysError = err instanceof Error ? err.message : 'Не удалось загрузить passkeys'
    } finally {
      passkeysLoading = false
    }
  }

  async function addPasskey() {
    passkeysError = ''
    passkeyAdding = true
    try {
      const grant = await confirmSecurity('passkey-add')
      if (!grant) return
      const { token, options } = await api.passkeys.registerBegin(grant)
      const cred = (await navigator.credentials.create(decodeCreationOptions(options))) as PublicKeyCredential | null
      if (!cred) throw new Error('Не удалось создать passkey')
      const name = prompt('Название passkey (например, «Ноутбук» или «Телефон»)', 'Passkey') ?? 'Passkey'
      await api.passkeys.registerFinish(token, name.trim() || 'Passkey', encodeCreatedCredential(cred), grant)
      await loadPasskeys()
    } catch (err) {
      passkeysError = err instanceof Error ? err.message : 'Не удалось добавить passkey'
    } finally {
      passkeyAdding = false
    }
  }

  async function removePasskey(id: number) {
    passkeysError = ''
    try {
      const grant = await confirmSecurity('passkey-remove')
      if (!grant) return
      await api.passkeys.remove(id, grant)
      passkeys = passkeys.filter((p) => p.id !== id)
    } catch (err) {
      passkeysError = err instanceof Error ? err.message : 'Не удалось удалить passkey'
    }
  }

  async function saveDisplayName() {
    profileError = ''
    try {
      await authStore.updateProfile({ displayName: displayName.trim() })
      profileSaved = true
      setTimeout(() => (profileSaved = false), 1500)
    } catch {
      profileError = 'Не удалось сохранить имя'
    }
  }

  async function saveBio() {
    profileError = ''
    try {
      await authStore.updateProfile({ bio: bio.trim() })
      profileSaved = true
      setTimeout(() => (profileSaved = false), 1500)
    } catch {
      profileError = 'Не удалось сохранить описание'
    }
  }

  // ---- email link/verify/unlink ----
  let emailInput = $state('')
  let emailCode = $state('')
  let emailStep = $state<'idle' | 'editing' | 'code-sent'>('idle')
  let emailGrant = ''
  let emailError = $state('')
  let emailBusy = $state(false)

  async function requestEmailLink(e: Event) {
    e.preventDefault()
    emailError = ''
    emailBusy = true
    try {
      const grant = await confirmSecurity('email-link')
      if (!grant) return
      await api.email.requestLink(emailInput.trim(), grant)
      emailGrant = grant
      emailStep = 'code-sent'
    } catch (err) {
      emailError =
        err instanceof ApiError && err.status === 503
          ? 'Почта не настроена на сервере -- обратитесь к администратору'
          : err instanceof ApiError && err.status === 409
            ? 'Эта почта уже привязана к другому аккаунту'
            : 'Не удалось отправить код'
    } finally {
      emailBusy = false
    }
  }

  async function confirmEmailLink(e: Event) {
    e.preventDefault()
    emailError = ''
    emailBusy = true
    try {
      const user = await api.email.confirmLink(emailCode.trim(), emailGrant)
      authStore.user = user
      emailStep = 'idle'
      emailGrant = ''
      emailInput = ''
      emailCode = ''
    } catch (err) {
      if (err instanceof ApiError && err.status === 403) emailStep = 'editing'
      emailError = err instanceof Error ? err.message : 'Неверный или истёкший код'
    } finally {
      emailBusy = false
    }
  }

  async function unlinkEmail() {
    emailError = ''
    try {
      const grant = await confirmSecurity('email-unlink')
      if (!grant) return
      const user = await api.email.unlink(grant)
      authStore.user = user
    } catch (err) {
      emailError = err instanceof ApiError ? err.message : 'Не удалось отвязать почту'
    }
  }

  // ---- two-factor auth ----
  let twoFactorError = $state('')
  let twoFactorBusy = $state(false)

  async function toggleTwoFactor(event: MouseEvent) {
    event.preventDefault()
    twoFactorError = ''
    twoFactorBusy = true
    try {
      const enabled = !authStore.user?.twoFactorEnabled
      const grant = await confirmSecurity('email-factor')
      if (!grant) return
      const user = await api.setTwoFactor(enabled, grant)
      authStore.user = user
    } catch (err) {
      twoFactorError = err instanceof Error ? err.message : 'Не удалось изменить настройку'
    } finally {
      twoFactorBusy = false
    }
  }

  // ---- TOTP (AJ) -- an independent second-factor method alongside the
  // delivery-based code above; setup is generate-secret -> show QR -> user
  // confirms with a code from their app before it actually activates. ----
  let totpSetupData = $state<{ secret: string; otpauthUrl: string; qr: string } | undefined>(undefined)
  let totpCode = $state('')
  let totpGrant = ''
  let totpError = $state('')
  let totpBusy = $state(false)

  async function startTotpSetup() {
    totpError = ''
    totpBusy = true
    try {
      const grant = await confirmSecurity('totp-enable')
      if (!grant) return
      const setup = await api.totp.setup(grant)
      totpGrant = grant
      const qr = await toDataUrl(setup.otpauthUrl)
      totpSetupData = { ...setup, qr }
      totpCode = ''
    } catch {
      totpError = 'Не удалось начать настройку'
    } finally {
      totpBusy = false
    }
  }

  async function confirmTotp(e: Event) {
    e.preventDefault()
    totpError = ''
    totpBusy = true
    try {
      const user = await api.totp.confirm(totpCode.trim(), totpGrant)
      authStore.user = user
      totpSetupData = undefined
      totpCode = ''
      totpGrant = ''
    } catch (err) {
      if (err instanceof ApiError && err.status === 403) totpSetupData = undefined
      totpError = err instanceof Error ? err.message : 'Неверный код'
    } finally {
      totpBusy = false
    }
  }

  async function disableTotp() {
    totpError = ''
    totpBusy = true
    try {
      const grant = await confirmSecurity('totp-disable')
      if (!grant) return
      authStore.user = await api.totp.disable(grant)
    } catch {
      totpError = 'Не удалось отключить'
    } finally {
      totpBusy = false
    }
  }

  function toggleTotp(event: MouseEvent) {
    event.preventDefault()
    if (authStore.user?.totpEnabled) void disableTotp()
    else if (totpSetupData) totpSetupData = undefined
    else void startTotpSetup()
  }

  let chatFactorBusy = $state(false)
  let chatFactorError = $state('')
  const chatFactorAvailable = $derived(!!authStore.user?.totpEnabled ||
    !!authStore.user?.twoFactorEnabled && !!authStore.user?.emailVerified)

  async function toggleChatTwoFactor(event: MouseEvent) {
    event.preventDefault()
    chatFactorBusy = true
    chatFactorError = ''
    try {
      const enabled = !authStore.user?.chatTwoFactorEnabled
      const grant = await confirmSecurity('chat-factor')
      if (!grant) return
      authStore.user = await api.setChatTwoFactor(enabled, grant)
    } catch (err) {
      chatFactorError = err instanceof ApiError ? err.message : 'Не удалось изменить настройку'
    } finally {
      chatFactorBusy = false
    }
  }

  // ---- password change ----
  let currentPassword = $state('')
  let newPassword = $state('')
  let passwordError = $state('')
  let passwordSaved = $state(false)

  async function changePassword(e: Event) {
    e.preventDefault()
    passwordError = ''
    try {
      await api.changePassword(currentPassword, newPassword)
      currentPassword = ''
      newPassword = ''
      passwordSaved = true
      setTimeout(() => (passwordSaved = false), 1500)
    } catch (err) {
      passwordError =
        err instanceof ApiError && err.status === 401
          ? 'Неверный текущий пароль'
          : err instanceof ApiError && err.status === 400
            ? 'Пароль должен быть не короче 8 символов'
            : 'Не удалось изменить пароль'
    }
  }

  async function onAvatarChange(e: Event) {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file) return
    try {
      const dataUrl = await resizeImageToDataUrl(file, 128)
      await authStore.updateProfile({ avatar: dataUrl })
    } catch {
      profileError = 'Не удалось загрузить аватар'
    }
  }

  async function removeAvatar() {
    try {
      await authStore.updateProfile({ avatar: '' })
    } catch {
      profileError = 'Не удалось удалить аватар'
    }
  }

  // ---- extra avatars (H1b): a scrollable set beyond the primary one ----
  let avatarsBusy = $state(false)

  async function addExtraAvatar(e: Event) {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file || !authStore.user) return
    avatarsBusy = true
    profileError = ''
    try {
      const dataUrl = await resizeImageToDataUrl(file, 128)
      const next = [...authStore.user.avatars, dataUrl].slice(0, 8)
      await authStore.updateAvatars(next)
    } catch {
      profileError = 'Не удалось загрузить аватар'
    } finally {
      avatarsBusy = false
    }
  }

  async function removeExtraAvatar(dataUrl: string) {
    if (!authStore.user) return
    try {
      await authStore.updateAvatars(authStore.user.avatars.filter((a) => a !== dataUrl))
    } catch {
      profileError = 'Не удалось удалить аватар'
    }
  }

  /** Swaps an extra avatar into the primary slot -- the previous primary
   * joins the extra set instead of being lost. */
  async function makeAvatarPrimary(dataUrl: string) {
    if (!authStore.user) return
    const previousPrimary = authStore.user.avatar
    const nextExtras = authStore.user.avatars.filter((a) => a !== dataUrl)
    if (previousPrimary) nextExtras.unshift(previousPrimary)
    try {
      await authStore.updateProfile({ avatar: dataUrl })
      await authStore.updateAvatars(nextExtras.slice(0, 8))
    } catch {
      profileError = 'Не удалось изменить основной аватар'
    }
  }

  // L: drag-reorder the extra avatars -- same drag/drop pattern as
  // ChatView's attach tray (dataUrls are unique within this list, so they
  // double as item ids; a duplicate upload is vanishingly unlikely and
  // harmless here even if it did happen -- worst case both copies move
  // together on drag).
  let dragAvatar: string | undefined = $state(undefined)
  let dragOverAvatar: string | undefined = $state(undefined)

  function onAvatarDragStart(e: DragEvent, a: string) {
    dragAvatar = a
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', a)
    }
  }

  function onAvatarDragOver(e: DragEvent, a: string) {
    e.preventDefault()
    if (dragAvatar && dragAvatar !== a) dragOverAvatar = a
  }

  async function onAvatarDrop(e: DragEvent, a: string) {
    e.preventDefault()
    dragOverAvatar = undefined
    if (!dragAvatar || dragAvatar === a || !authStore.user) return
    const list = [...authStore.user.avatars]
    const from = list.indexOf(dragAvatar)
    const to = list.indexOf(a)
    dragAvatar = undefined
    if (from === -1 || to === -1) return
    const [moved] = list.splice(from, 1)
    list.splice(to, 0, moved)
    try {
      await authStore.updateAvatars(list)
    } catch {
      profileError = 'Не удалось изменить порядок аватарок'
    }
  }

  function onAvatarDragEnd() {
    dragAvatar = undefined
    dragOverAvatar = undefined
  }

  let devices = $state<DeviceLists>({ cameras: [], microphones: [], speakers: [] })
  let needsPermission = $state(false)

  // Android picks the microphone in the OS, not in the WebView: enumerateDevices
  // there reports a single default input, so a Bluetooth headset's microphone
  // never appeared in the list above. These come from the native AudioManager
  // bridge instead.
  interface AndroidInput { id: string; label: string; selected: boolean }
  let androidInputs = $state<AndroidInput[]>([])
  let androidInputId = $state('default')

  async function refreshAndroidInputs() {
    if (!isAndroidApp) return
    const list = await androidRequest<AndroidInput[]>('audioInputs')
    if (!Array.isArray(list)) return
    androidInputs = list
    androidInputId = list.find((item) => item.selected)?.id ?? list[0]?.id ?? 'default'
  }

  async function selectAndroidInput(event: Event) {
    const id = (event.target as HTMLSelectElement).value
    androidInputId = id
    await androidRequest('audioInput', { id })
    // The system can move the route back (headset connects/disconnects), so
    // re-read what the native side reports after applying.
    void refreshAndroidInputs()
  }

  async function refreshDevices() {
    devices = await listDevices()
    needsPermission = devices.microphones.length > 0 && devices.microphones.every((d) => !d.label)
  }

  onMount(refreshDevices)
  onMount(refreshAndroidInputs)
  onMount(() => {
    if (!chatStore.blockedLoaded) void chatStore.loadBlocked()
  })
  onMount(loadSessions)
  onMount(loadPasskeys)

  let micPermissionError = $state('')
  let cameraPermissionError = $state('')

  // Two independent requests, not one combined getUserMedia({audio,video})
  // call -- a single combined request can end up only visibly prompting for
  // one of the two (observed: camera prompt appears, mic doesn't), likely
  // because the browser coalesces them into one dialog that doesn't always
  // render both toggles correctly, or because one was already in a
  // permanently-denied state that silently drops out of the combined
  // request instead of failing loudly. Separate requests give each
  // permission its own independent prompt cycle.
  async function requestMicPermission() {
    micPermissionError = ''
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      stream.getTracks().forEach((t) => t.stop())
    } catch {
      micPermissionError = 'Доступ к микрофону не предоставлен. Проверьте разрешения сайта в настройках браузера.'
    }
    await refreshDevices()
  }

  async function requestCameraPermission() {
    cameraPermissionError = ''
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ video: { frameRate: { max: MAX_CAMERA_FPS } } })
      stream.getTracks().forEach((t) => t.stop())
    } catch {
      cameraPermissionError = 'Доступ к камере не предоставлен. Проверьте разрешения сайта в настройках браузера.'
    }
    await refreshDevices()
  }

  // AE: same "request access" pattern as mic/camera above, for the two
  // other browser permissions the app can use (live location sharing --
  // planned, section AA/live-location -- and desktop push notifications).
  let geoPermissionError = $state('')
  let notificationPermissionError = $state('')
  let androidVersion = $state('')
  onMount(() => {
    if (isAndroidApp) void androidRequest<string>('appVersion').then(version => { androidVersion = version ?? '' })
  })

  function requestGeoPermission() {
    geoPermissionError = ''
    if (!('geolocation' in navigator)) {
      geoPermissionError = 'Геолокация не поддерживается этим браузером.'
      return
    }
    navigator.geolocation.getCurrentPosition(
      () => {},
      () => {
        geoPermissionError = 'Доступ к геопозиции не предоставлен. Проверьте разрешения сайта в настройках браузера.'
      },
    )
  }

  async function requestNotificationPermission() {
    notificationPermissionError = ''
    if (isAndroidApp) {
      await notificationPrefs.request()
      if (!notificationPrefs.enabled) notificationPermissionError = 'Разрешите уведомления в настройках Android.'
      return
    }
    if (!('Notification' in window)) {
      notificationPermissionError = 'Уведомления не поддерживаются этим браузером.'
      return
    }
    const result = await Notification.requestPermission()
    if (result !== 'granted') {
      notificationPermissionError = 'Разрешение на уведомления не предоставлено. Проверьте настройки браузера.'
    }
  }

  let micLevel = $state(0)
  let micError = $state('')
  let meterPipeline: LocalAudioPipeline | undefined
  const meterMicId = $derived(mediaSettings.value.micId)
  const meterNoiseSuppression = $derived(mediaSettings.value.rnnoiseEnabled)
  const meterGain = $derived(mediaSettings.value.micGain)

  $effect(() => {
    if (activeTab !== 'media') return
    let cancelled = false
    micLevel = 0
    micError = ''
    const micId = meterMicId
    void untrack(() => createLocalAudioPipeline(micId, meterNoiseSuppression, meterGain)).then(pipeline => {
      if (cancelled) {
        pipeline.close()
        return
      }
      meterPipeline = pipeline
      pipeline.setRnnoiseEnabled(meterNoiseSuppression)
      pipeline.setGain(displayGain)
      pipeline.watchLevel(level => { micLevel = level })
    }).catch(() => {
      if (!cancelled) micError = 'Не удалось получить доступ к микрофону для проверки уровня звука'
    })
    return () => {
      cancelled = true
      meterPipeline?.close()
      meterPipeline = undefined
    }
  })
  $effect(() => {
    const enabled = meterNoiseSuppression
    meterPipeline?.setRnnoiseEnabled(enabled)
  })
  $effect(() => {
    const gain = meterGain
    meterPipeline?.setGain(gain)
  })

  // Local mirror for the slider's DOM value, not bound straight to
  // mediaSettings.value.micGain -- the mic level meter re-renders this
  // component every animation frame, which would otherwise reset the
  // slider's value attribute back to the last *committed* gain on every
  // frame and make the thumb fight the drag.
  let displayGain = $state(mediaSettings.value.micGain)
  $effect(() => {
    displayGain = mediaSettings.value.micGain
  })

  function onGainInput(e: Event) {
    displayGain = Number((e.target as HTMLInputElement).value)
    meterPipeline?.setGain(displayGain)
  }
  function setRnnoiseScopes(conference: boolean, chat: boolean) {
    void mediaSettings.update({
      rnnoiseEnabled: conference || chat,
      noiseSuppressionScope: conference && chat ? 'all' : chat ? 'chat' : 'conference',
    })
  }

  function onGainCommit(e: Event) {
    void mediaSettings.update({ micGain: Number((e.target as HTMLInputElement).value) })
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && !securityAction && settingsOverlay.hide()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="modal-overlay"
  onclick={(e) => {
    if (e.target === e.currentTarget) settingsOverlay.hide()
  }}
>
<div class="settings-modal" role="dialog" aria-modal="true" aria-labelledby="settings-title">
  <header class="settings-heading">
    <AppMenuButton />
    <button type="button" class="icon-btn ghost" onclick={() => settingsOverlay.hide()} aria-label="Назад">
      <Icon name="arrow-left" size={19} />
    </button>
    <h1 id="settings-title">Настройки</h1>
  </header>

  <nav class="settings-nav" aria-label="Разделы настроек">
    <button type="button" class="icon-btn ghost settings-nav-arrow previous" disabled={!canScrollTabsBack}
      aria-label="Предыдущие разделы" onclick={() => scrollTabs(-1)}>
      <Icon name="chevron-down" size={16} />
    </button>
    <div class="settings-tabs" bind:this={tabsEl} onscroll={updateTabScroll}>
      <div class="settings-tabs-inner">
        {#each tabs as t (t.id)}
          <button type="button" class="settings-tab" aria-current={activeTab === t.id ? 'page' : undefined}
            onclick={() => selectTab(t.id)}>
            <span class="settings-tab-icon"><Icon name={t.icon} size={18} /></span>
            {t.label}
          </button>
        {/each}
      </div>
    </div>
    <button type="button" class="icon-btn ghost settings-nav-arrow next" disabled={!canScrollTabsForward}
      aria-label="Следующие разделы" onclick={() => scrollTabs(1)}>
      <Icon name="chevron-down" size={16} />
    </button>
  </nav>


  <div class="settings-content" bind:this={settingsContent}>
  {#if activeTab === 'profile'}
  {#if isAndroidApp}
    <div class="card stack">
      <h3>Приложение Android</h3>
      {#if androidVersion}<p class="hint">Версия {androidVersion}</p>{/if}
      <button type="button" onclick={() => void androidRequest('checkUpdate')}>Проверить обновления</button>
    </div>
    {#if androidChatCache.available()}<AndroidChatStorage />{/if}
  {/if}
  <div class="card stack">
    <div class="row profile-row">
      <div class="avatar-upload-wrap">
        <label class="avatar-upload">
          <Avatar
            username={authStore.user?.username ?? ''}
            displayName={authStore.user?.displayName ?? ''}
            src={authStore.user?.avatar || undefined}
          />
          <input type="file" accept="image/*" onchange={onAvatarChange} hidden />
          <span class="avatar-upload-hint">Изменить</span>
        </label>
        {#if authStore.user?.avatar}
          <button class="icon-btn danger avatar-remove" onclick={removeAvatar} aria-label="Удалить аватар">
            <Icon name="x" size={14} />
          </button>
        {/if}
      </div>
      <div class="field" style="flex: 1">
        <label for="displayName">Имя</label>
        <input id="displayName" type="text" bind:value={displayName} onchange={saveDisplayName} />
      </div>
    </div>
    <div class="field">
      <label for="bio">О себе</label>
      <textarea
        id="bio"
        rows="3"
        maxlength={MAX_BIO_LENGTH}
        bind:value={bio}
        onchange={saveBio}
        placeholder="Пара слов о себе"
      ></textarea>
      <span class="bio-counter" class:bio-counter-full={bio.length >= MAX_BIO_LENGTH}>{bio.length}/{MAX_BIO_LENGTH}</span>
    </div>
    {#if profileSaved}<p class="hint">Сохранено</p>{/if}
    {#if profileError}<p class="error">{profileError}</p>{/if}
  </div>

  <div class="card stack">
    <h3>Дополнительные аватарки</h3>
    <p class="hint">Основная аватарка -- та, что выше. Здесь можно хранить ещё несколько, переключаться между ними и перетаскивать, чтобы изменить порядок.</p>
    <div class="avatar-strip">
      {#each authStore.user?.avatars ?? [] as a (a)}
        <div
          class="avatar-strip-item"
          class:drag-over={dragOverAvatar === a}
          class:dragging={dragAvatar === a}
          draggable="true"
          ondragstart={(e) => onAvatarDragStart(e, a)}
          ondragover={(e) => onAvatarDragOver(e, a)}
          ondrop={(e) => onAvatarDrop(e, a)}
          ondragend={onAvatarDragEnd}
        >
          <button type="button" class="avatar-strip-thumb" onclick={() => makeAvatarPrimary(a)} title="Сделать основной">
            <img src={a} alt="" />
          </button>
          <button type="button" class="icon-btn ghost avatar-strip-remove" onclick={() => removeExtraAvatar(a)} aria-label="Удалить">
            <Icon name="x" size={12} />
          </button>
        </div>
      {/each}
      {#if (authStore.user?.avatars.length ?? 0) < 8}
        <label class="avatar-strip-add">
          <Icon name="plus" size={18} />
          <input type="file" accept="image/*" onchange={addExtraAvatar} hidden disabled={avatarsBusy} />
        </label>
      {/if}
    </div>
  </div>

  <div class="card stack">
    <h3>Почта</h3>
    {#if authStore.user?.emailVerified && emailStep === 'idle'}
      <span>{authStore.user.email}</span>
      <div class="row">
        <button type="button" onclick={() => (emailStep = 'editing')}>Изменить</button>
        <button type="button" class="danger" onclick={unlinkEmail}>Отвязать</button>
      </div>
    {:else if emailStep === 'code-sent'}
      <form class="stack" onsubmit={confirmEmailLink}>
        <p class="hint">Код отправлен на {emailInput}.</p>
        <div class="field">
          <label for="email-code">Код из письма</label>
          <input id="email-code" type="text" inputmode="numeric" bind:value={emailCode} />
        </div>
        <div class="row">
          <button class="primary" type="submit" disabled={emailBusy}>Подтвердить</button>
          <button type="button" onclick={() => (emailStep = 'idle')}>Отмена</button>
        </div>
      </form>
    {:else}
      <form class="stack" onsubmit={requestEmailLink}>
        <div class="field">
          <label for="email-input">{authStore.user?.emailVerified ? 'Новая почта' : 'Привязать почту'}</label>
          <input id="email-input" type="email" bind:value={emailInput} placeholder="you@example.com" required />
        </div>
        <div class="row">
          <button class="primary" type="submit" disabled={emailBusy}>Отправить код</button>
          {#if authStore.user?.emailVerified}
            <button type="button" onclick={() => (emailStep = 'idle')}>Отмена</button>
          {/if}
        </div>
      </form>
    {/if}
    {#if emailError}<p class="error">{emailError}</p>{/if}
  </div>

  <div class="card stack">
    <h3>Пароль</h3>
    <form class="stack" onsubmit={changePassword}>
      <div class="field">
        <label for="current-password">Текущий пароль</label>
        <input id="current-password" type="password" bind:value={currentPassword} autocomplete="current-password" />
      </div>
      <div class="field">
        <label for="new-password">Новый пароль</label>
        <input id="new-password" type="password" bind:value={newPassword} autocomplete="new-password" />
      </div>
      <button class="primary" type="submit">Изменить пароль</button>
    </form>
    {#if passwordSaved}<p class="hint">Пароль изменён.</p>{/if}
    {#if passwordError}<p class="error">{passwordError}</p>{/if}
  </div>
  {/if}

  {#if activeTab === 'media'}
  <div class="card stack">
    {#if isAndroidApp && androidInputs.length > 0}
      <div class="field">
        <label for="android-mic">Микрофон устройства</label>
        <select id="android-mic" value={androidInputId} onchange={selectAndroidInput}>
          {#each androidInputs as input (input.id)}
            <option value={input.id}>{input.label}</option>
          {/each}
        </select>
        <p class="hint">
          С подключёнными Bluetooth-наушниками система часто оставляет микрофон телефона.
          Здесь выбирается, какой микрофон использовать на самом деле.
        </p>
      </div>
    {/if}
    <div class="field">
      <label for="mic">Микрофон</label>
      <select
        id="mic"
        value={mediaSettings.value.micId ?? ''}
        onchange={(e) => mediaSettings.update({ micId: (e.target as HTMLSelectElement).value || undefined })}
      >
        <option value="">По умолчанию</option>
        {#each devices.microphones as d (d.deviceId)}
          <option value={d.deviceId}>{d.label}</option>
        {/each}
      </select>
      <div class="meter" role="meter" aria-label="Уровень микрофона" aria-valuenow={micLevel} aria-valuemin="0" aria-valuemax="100">
        <div class="meter-fill" style="width: {micLevel}%"></div>
      </div>
      {#if micError}<p class="error">{micError}</p>{/if}
    </div>

    <div class="field">
      <label for="micGain">Усиление микрофона ({Math.round(displayGain * 100)}%)</label>
      <input
        id="micGain"
        type="range"
        min="0"
        max="2"
        step="0.05"
        value={displayGain}
        style="--fill: {(displayGain / 2) * 100}%"
        oninput={onGainInput}
        onchange={onGainCommit}
      />
    </div>

    <div class="field">
      <label for="camera">Камера</label>
      <select
        id="camera"
        value={mediaSettings.value.cameraId ?? ''}
        onchange={(e) => mediaSettings.update({ cameraId: (e.target as HTMLSelectElement).value || undefined })}
      >
        <option value="">По умолчанию</option>
        {#each devices.cameras as d (d.deviceId)}
          <option value={d.deviceId}>{d.label}</option>
        {/each}
      </select>
    </div>

    <div class="field">
      <label for="video-note-camera-remember">Запоминать переднюю или заднюю камеру для видеосообщений</label>
      <input id="video-note-camera-remember" type="checkbox" role="switch"
        checked={mediaSettings.value.rememberVideoNoteFacing}
        onchange={(e) => mediaSettings.update({ rememberVideoNoteFacing: e.currentTarget.checked })} />
    </div>

    {#if !mediaSettings.value.rememberVideoNoteFacing}
      <div class="field">
        <label for="video-note-default-camera">Камера для видеосообщений на телефоне</label>
        <select id="video-note-default-camera" value={mediaSettings.value.videoNoteDefaultFacing}
          onchange={(e) => mediaSettings.update({ videoNoteDefaultFacing: e.currentTarget.value === 'environment' ? 'environment' : 'user' })}>
          <option value="user">Передняя</option>
          <option value="environment">Задняя</option>
        </select>
      </div>
    {/if}

    <div class="field">
      <label for="speaker">Динамики</label>
      <select
        id="speaker"
        disabled={!supportsSinkId}
        value={mediaSettings.value.speakerId ?? ''}
        onchange={(e) => mediaSettings.update({ speakerId: (e.target as HTMLSelectElement).value || undefined })}
      >
        <option value="">По умолчанию</option>
        {#each devices.speakers as d (d.deviceId)}
          <option value={d.deviceId}>{d.label}</option>
        {/each}
      </select>
      {#if !supportsSinkId}<p class="hint">Браузер не поддерживает выбор устройства вывода.</p>{/if}
    </div>
  </div>

  <div class="card stack">
    <strong>Шумоподавление (RNNoise)</strong>
    <label class="row">
      <span>Звонки и конференции</span>
      <input type="checkbox" checked={rnnoiseAppliesTo('conference')}
        onchange={(event) => setRnnoiseScopes(event.currentTarget.checked, rnnoiseAppliesTo('chat'))} />
    </label>
    <label class="row">
      <span>Голосовые и видеосообщения</span>
      <input type="checkbox" checked={rnnoiseAppliesTo('chat')}
        onchange={(event) => setRnnoiseScopes(rnnoiseAppliesTo('conference'), event.currentTarget.checked)} />
    </label>
    <div class="row">
      <span>Всегда идти через сервер (force relay)</span>
      <input
        type="checkbox"
        checked={mediaSettings.value.forceRelay}
        onchange={(e) => mediaSettings.update({ forceRelay: (e.target as HTMLInputElement).checked })}
      />
    </div>
    <p class="hint">
      Force relay полезен, если прямое P2P-соединение не устанавливается — трафик идёт через ваш сервер вместо
      прямого соединения. Можно переключить и во время звонка.
    </p>
  </div>
  {/if}

  {#if activeTab === 'notifications'}
  <div class="card stack">
    <label class="row">
      <span>{isAndroidApp ? 'Уведомления о сообщениях и звонках' : 'Уведомления браузера о новых сообщениях'}</span>
      <input
        type="checkbox"
        disabled={!notificationPrefs.supported}
        checked={notificationPrefs.enabled}
        onchange={(e) => {
          if ((e.target as HTMLInputElement).checked) void notificationPrefs.request()
          else notificationPrefs.disable()
        }}
      />
    </label>
    {#if !notificationPrefs.supported}
      <p class="hint">Браузер не поддерживает уведомления.</p>
    {:else if isAndroidApp && notificationPrefs.enabled && !notificationPrefs.backgroundDelivery}
      <p class="hint">Уведомления приходят, пока приложение подключено. Для доставки после закрытия нужен Firebase.</p>
    {/if}
  </div>
  {/if}

  {#if activeTab === 'chats'}
  <!-- AP: was two separate one-setting .card blocks (conference toggle,
       send-key select) with no heading of their own -- exactly the
       "one toggle = one card" bloat flagged in TELEGRAM-COMPARISON-REPORT.md
       #1 (vs Telegram's Island grouping several related settings under one
       header). Merged into one "Общие" card; the sections below already had
       their own <h3> and stay separate cards, that grouping was already
       right. -->
  <div class="card stack">
    <h3>Общие</h3>
    <div class="row">
      <span>Показывать чаты с конференций в общем списке «Все»</span>
      <input
        type="checkbox"
        checked={chatPrefs.showConferenceInAll}
        onchange={(e) => chatPrefs.set((e.target as HTMLInputElement).checked)}
      />
    </div>
    <p class="hint">
      Если выключить, чаты конференций останутся доступны в папке «С конференций», но не будут смешиваться с личными
      чатами.
    </p>
    <div class="field">
      <label for="send-key">Отправка сообщения</label>
      <select
        id="send-key"
        value={chatPrefs.sendKey}
        onchange={(e) => {
          const v = (e.target as HTMLSelectElement).value
          chatPrefs.setSendKey(
            v === 'ctrl-enter' || v === 'shift-enter' || v === 'enter-ctrl-newline' ? v : 'enter',
          )
        }}
      >
        <option value="enter">Enter — отправить, Shift+Enter — новая строка</option>
        <option value="ctrl-enter">Ctrl+Enter — отправить, Enter — новая строка</option>
        <option value="shift-enter">Shift+Enter — отправить, Enter — новая строка</option>
        <option value="enter-ctrl-newline">Enter — отправить, Ctrl+Enter — новая строка</option>
      </select>
    </div>
  </div>

  <div class="card stack">
    <div class="field">
      <label for="record-gesture">Запись голосовых и видеосообщений</label>
      <select id="record-gesture" value={chatPrefs.recordGesture}
        onchange={(event) => chatPrefs.setRecordGesture(event.currentTarget.value === 'tap' ? 'tap' : 'hold')}>
        <option value="hold">Удерживать кнопку</option>
        <option value="tap">Нажать для начала и остановки</option>
      </select>
    </div>
  </div>
  <div class="card stack">
    <h3>Внешний вид чатов</h3>
    <div class="field">
      <label for="accent-color">Цвет акцента</label>
      <div class="accent-swatches">
        {#each ACCENT_PRESETS as preset (preset.value)}
          <button
            type="button"
            class="accent-swatch"
            class:active={chatAppearance.accent === preset.value}
            style="background: {preset.value}"
            title={preset.name}
            aria-label={preset.name}
            onclick={() => chatAppearance.setAccent(preset.value)}
          ></button>
        {/each}
        <input
          id="accent-color"
          type="color"
          value={chatAppearance.accent}
          onchange={(e) => chatAppearance.setAccent((e.target as HTMLInputElement).value)}
        />
      </div>
    </div>
    <div class="field">
      <label for="font-size">Размер шрифта сообщений</label>
      <select
        id="font-size"
        value={chatAppearance.fontSize}
        onchange={(e) => chatAppearance.setFontSize((e.target as HTMLSelectElement).value as FontSize)}
      >
        <option value="small">Мелкий</option>
        <option value="medium">Обычный</option>
        <option value="large">Крупный</option>
      </select>
    </div>
    <div class="field">
      <label for="chat-background">Фон чата по умолчанию</label>
      <button type="button" id="chat-background" class="ghost" onclick={() => (backgroundModalOpen = true)}>
        Изменить фон…
      </button>
      <p class="hint">Применяется ко всем чатам, если для конкретного чата не выбран свой фон.</p>
    </div>
  </div>

  <div class="card stack">
    <h3>Ответы и реакции</h3>
    <div class="field">
      <label for="double-click">Двойной клик по сообщению</label>
      <select
        id="double-click"
        value={chatPrefs.doubleClickAction}
        onchange={(e) => chatPrefs.setDoubleClickAction((e.target as HTMLSelectElement).value as DoubleClickAction)}
      >
        <option value="reply">Ответить</option>
        <option value="react">Быстрая реакция</option>
      </select>
    </div>
    <div class="field">
      <label for="quick-reaction-btn">Быстрая реакция</label>
      <div class="quick-reaction-trigger">
        <button type="button" id="quick-reaction-btn" class="quick-reaction-btn" onclick={() => (quickReactionPickerOpen = !quickReactionPickerOpen)}>
          {chatPrefs.quickReactionEmoji}
        </button>
        {#if quickReactionPickerOpen}
          <div class="quick-reaction-popover">
            <EmojiPicker
              onPick={(emoji) => {
                chatPrefs.setQuickReactionEmoji(emoji)
                quickReactionPickerOpen = false
              }}
              onClose={() => (quickReactionPickerOpen = false)}
            />
          </div>
        {/if}
      </div>
    </div>
    <p class="hint">На сенсорном экране свайп по сообщению всегда открывает ответ, независимо от этой настройки.</p>
  </div>

  <div class="card stack">
    <h3>Удаление сообщений</h3>
    <div class="field">
      <label for="delete-scope">По умолчанию удалять</label>
      <select
        id="delete-scope"
        value={chatPrefs.defaultDeleteScope}
        onchange={(e) => chatPrefs.setDefaultDeleteScope((e.target as HTMLSelectElement).value as DeleteScope)}
      >
        <option value="everyone">Для всех</option>
        <option value="me">Только у себя</option>
      </select>
    </div>
    <p class="hint">Выбор всегда можно поменять прямо в окне подтверждения удаления -- это только предустановленный вариант.</p>
  </div>
  {/if}

  {#if activeTab === 'privacy'}
  {#if isAndroidApp}
    <div class="card stack">
      <h3>Геопозиция в Android</h3>
      <label class="field">
        Расход батареи при трансляции
        <select value={liveGeo.androidMode} onchange={event => {
          const mode = event.currentTarget.value
          if (mode === 'balanced' || mode === 'saver' || mode === 'precise') void liveGeo.setAndroidMode(mode)
        }}>
          <option value="balanced">Сбалансированный</option>
          <option value="saver">Экономия батареи</option>
          <option value="precise">Точная геопозиция</option>
        </select>
      </label>
      {#if liveGeo.active.length}
        <button type="button" onclick={() => void liveGeo.resumeAndroid()}>Возобновить передачу на устройстве</button>
      {/if}
    </div>
  {/if}
  <div class="card stack">
    <h3>Запросить разрешение на доступ</h3>
    {#if needsPermission}
      <p class="hint">Разрешите доступ к камере и микрофону, чтобы увидеть названия устройств.</p>
    {:else}
      <p class="hint">Если браузер перестал давать доступ (это иногда случается само по себе), запросите его заново.</p>
    {/if}
    <div class="permission-buttons">
      <button class="icon-btn" onclick={requestMicPermission} aria-label="Запросить доступ к микрофону" title="Микрофон">
        <Icon name="mic" />
      </button>
      <button class="icon-btn" onclick={requestCameraPermission} aria-label="Запросить доступ к камере" title="Камера">
        <Icon name="camera" />
      </button>
      <button class="icon-btn" onclick={requestGeoPermission} aria-label="Запросить доступ к геопозиции" title="Геопозиция">
        <Icon name="map-pin" />
      </button>
      <button class="icon-btn" onclick={requestNotificationPermission} aria-label="Запросить доступ к уведомлениям" title="Уведомления">
        <Icon name="bell" />
      </button>
    </div>
    {#if micPermissionError}<p class="error">{micPermissionError}</p>{/if}
    {#if cameraPermissionError}<p class="error">{cameraPermissionError}</p>{/if}
    {#if geoPermissionError}<p class="error">{geoPermissionError}</p>{/if}
    {#if notificationPermissionError}<p class="error">{notificationPermissionError}</p>{/if}
  </div>

  <div class="card stack">
    <h3>Активные сеансы</h3>
    {#if sessionsLoading}
      <p class="hint">Загрузка…</p>
    {:else if sessions.length === 0}
      <p class="hint">Нет данных о сеансах.</p>
    {:else}
      {#each sessions as sess (sess.id)}
        <div class="row session-row">
          <div class="stack session-info">
            <span>{sess.device}{sess.current ? ' (текущий)' : ''}</span>
            <span class="hint">
              Активность: {formatSessionTime(sess.lastActiveAt)} · Вход: {formatSessionTime(sess.createdAt)}{#if sess.ip}
                · {sess.ip}{/if}{#if sess.city}
                ({sess.city}){/if}
            </span>
          </div>
          {#if !sess.current}
            <button type="button" class="danger" onclick={() => revokeSession(sess.id)}>Завершить</button>
          {/if}
        </div>
      {/each}
      {#if sessions.some((s) => !s.current)}
        <button type="button" class="danger" onclick={revokeOtherSessions}>Завершить все остальные сеансы</button>
      {/if}
    {/if}
    {#if sessionsError}<p class="error">{sessionsError}</p>{/if}
  </div>
  <div class="card stack">
    <h3>Код блокировки экрана</h3>
    <p class="hint">
      Локальный код для блокировки экрана на этом устройстве -- никак не связан с паролем аккаунта и никуда не
      отправляется. Если код забыт, сбросить его можно только сняв блокировку через очистку данных сайта.
    </p>
    {#if lockEditing}
      <form class="stack" onsubmit={saveLockCode}>
        {#if lockStore.passcodeSet}
          <div class="field">
            <label for="lock-current">Текущий код</label>
            <input id="lock-current" type="password" inputmode="numeric" bind:value={lockCurrentCode} />
          </div>
        {/if}
        <div class="field">
          <label for="lock-new">{lockStore.passcodeSet ? 'Новый код' : 'Новый код (минимум 4 символа)'}</label>
          <input id="lock-new" type="password" inputmode="numeric" bind:value={lockNewCode} />
        </div>
        {#if lockError}<p class="error">{lockError}</p>{/if}
        <div class="row">
          <button class="primary" type="submit">Сохранить</button>
          {#if lockStore.passcodeSet}
            <button type="button" class="danger" onclick={removeLockCode}>Убрать код</button>
          {/if}
          <button type="button" onclick={() => (lockEditing = false)}>Отмена</button>
        </div>
      </form>
    {:else}
      <div class="row">
        <span>{lockStore.passcodeSet ? 'Код установлен' : 'Код не установлен'}</span>
        <button type="button" onclick={startLockEdit}>{lockStore.passcodeSet ? 'Изменить' : 'Установить код'}</button>
      </div>
      {#if lockSaved}<p class="hint">Сохранено.</p>{/if}
    {/if}
    {#if lockStore.passcodeSet}
      <div class="field">
        <label for="auto-lock">Автоблокировка</label>
        <select
          id="auto-lock"
          value={lockStore.autoLockMode}
          onchange={(e) => lockStore.setAutoLockMode((e.target as HTMLSelectElement).value as AutoLockMode)}
        >
          {#each autoLockOptions as opt (opt.value)}
            <option value={opt.value}>{opt.label}</option>
          {/each}
        </select>
      </div>
    {/if}
  </div>
  <div class="card stack">
    <label class="row">
      <span>Только мои контакты могут создавать со мной секретные чаты</span>
      <input type="checkbox" checked={authStore.user?.settings.secretChatsContactsOnly !== false} disabled={secretPrivacySaving}
        onchange={(e) => saveSecretPrivacy(e.currentTarget.checked)} />
    </label>
    {#if secretPrivacyError}<p class="error">{secretPrivacyError}</p>{/if}
  </div>
  <div class="card stack">
    <div class="row">
      <span>Показывать моё имя при пересылке по умолчанию</span>
      <input
        type="checkbox"
        checked={privacyPrefs.showNameOnForward}
        onchange={(e) => privacyPrefs.set((e.target as HTMLInputElement).checked)}
      />
    </div>
    <p class="hint">
      Управляет тем, отмечена ли по умолчанию галочка «Показать отправителя» в диалоге пересылки. Когда отправитель
      показывается, указывается и отображаемое имя, и юзернейм (@логин).
    </p>
  </div>
  <div class="card stack">
    <h3>Двухфакторная аутентификация</h3>
    <div class="row">
      <label for="two-factor-delivery">Код на почту</label>
      <input
        id="two-factor-delivery"
        type="checkbox"
        role="switch"
        checked={authStore.user?.twoFactorEnabled ?? false}
        disabled={twoFactorBusy || (!authStore.user?.emailVerified && !authStore.user?.twoFactorEnabled)}
        onclick={toggleTwoFactor}
      />
    </div>
    {#if !authStore.user?.emailVerified}
      <p class="hint">Требуется привязанная и подтверждённая почта (вкладка «Профиль»).</p>
    {/if}
    {#if twoFactorError}<p class="error">{twoFactorError}</p>{/if}
    <div class="row">
      <label for="two-factor-totp">Код из приложения-аутентификатора</label>
      <input id="two-factor-totp" type="checkbox" role="switch" checked={authStore.user?.totpEnabled ?? false}
        disabled={totpBusy} onclick={toggleTotp} />
    </div>
    {#if totpSetupData}
      <form class="stack" onsubmit={confirmTotp}>
        <img src={totpSetupData.qr} alt="QR-код для приложения-аутентификатора" width="200" height="200" />
        <p class="hint">Отсканируйте QR в приложении-аутентификаторе, или введите секрет вручную: <code>{totpSetupData.secret}</code></p>
        <div class="field">
          <label for="totp-code">Код из приложения</label>
          <input id="totp-code" type="text" inputmode="numeric" bind:value={totpCode} required />
        </div>
        <div class="row">
          <button class="primary" type="submit" disabled={totpBusy}>Подтвердить</button>
          <button type="button" onclick={() => (totpSetupData = undefined)}>Отмена</button>
        </div>
      </form>
    {/if}
    {#if totpError}<p class="error">{totpError}</p>{/if}
    <div class="row">
      <label for="two-factor-chat">Код в чат Frunicate</label>
      <input id="two-factor-chat" type="checkbox" role="switch" checked={authStore.user?.chatTwoFactorEnabled ?? false}
        disabled={!chatFactorAvailable || chatFactorBusy || twoFactorBusy || totpBusy} onclick={toggleChatTwoFactor} />
    </div>
    {#if !chatFactorAvailable}<p class="hint">Сначала включите код на почту или приложение-аутентификатор.</p>{/if}
    {#if chatFactorError}<p class="error" role="alert">{chatFactorError}</p>{/if}
  </div>
  <div class="card stack">
    <h3>Passkeys</h3>
    {#if !isWebAuthnSupported()}
      <p class="hint">Этот браузер не поддерживает passkeys.</p>
    {:else}
      <p class="hint">Вход по отпечатку пальца, лицу или ключу устройства вместо пароля.</p>
      {#if passkeysLoading}
        <p class="hint">Загрузка…</p>
      {:else if passkeys.length === 0}
        <p class="hint">Passkeys ещё не добавлены.</p>
      {:else}
        <div class="stack">
          {#each passkeys as p (p.id)}
            <div class="row">
              <span>{p.name}</span>
              <button type="button" class="icon-btn ghost" onclick={() => removePasskey(p.id)} aria-label="Удалить passkey">
                <Icon name="trash" size={14} />
              </button>
            </div>
          {/each}
        </div>
      {/if}
      <button type="button" onclick={addPasskey} disabled={passkeyAdding}>
        {passkeyAdding ? 'Добавление…' : 'Добавить passkey'}
      </button>
      {#if passkeysError}<p class="error">{passkeysError}</p>{/if}
    {/if}
  </div>
  <div class="card stack">
    <h3>Пароль для чувствительных сообщений</h3>
    <p class="hint">
      Сообщения, отмеченные отправителем как чувствительные (значок замка в чате), скрыты за этим паролем -- никак не
      связан с паролем аккаунта.
    </p>
    {#if vaultEditing}
      <form class="stack" onsubmit={saveVaultPassword}>
        {#if vaultStore.hasPassword}
          <div class="field">
            <label for="vault-current">Текущий пароль</label>
            <input id="vault-current" type="password" bind:value={vaultCurrentPassword} />
          </div>
        {/if}
        <div class="field">
          <label for="vault-new">{vaultStore.hasPassword ? 'Новый пароль' : 'Новый пароль (минимум 4 символа)'}</label>
          <input id="vault-new" type="password" bind:value={vaultNewPassword} />
        </div>
        {#if vaultError}<p class="error">{vaultError}</p>{/if}
        <div class="row">
          <button class="primary" type="submit">Сохранить</button>
          {#if vaultStore.hasPassword}
            <button type="button" class="danger" onclick={removeVaultPassword}>Убрать пароль</button>
          {/if}
          <button type="button" onclick={() => (vaultEditing = false)}>Отмена</button>
        </div>
      </form>
    {:else}
      <div class="row">
        <span>{vaultStore.hasPassword ? 'Пароль установлен' : 'Пароль не установлен'}</span>
        <button type="button" onclick={startVaultEdit}>{vaultStore.hasPassword ? 'Изменить' : 'Установить пароль'}</button>
      </div>
      {#if vaultSaved}<p class="hint">Сохранено.</p>{/if}
    {/if}
  </div>
  <div class="card stack">
    <h3>Заблокированные пользователи</h3>
    {#if chatStore.blockedUsernames.length === 0}
      <p class="hint">Никто не заблокирован. Заблокировать можно из меню чата.</p>
    {:else}
      {#each chatStore.blockedUsernames as username (username)}
        <div class="row blocked-row">
          <span>{username}</span>
          <button type="button" onclick={() => chatStore.unblockUser(username)}>Разблокировать</button>
        </div>
      {/each}
    {/if}
  </div>
  {/if}
  </div>
</div>
</div>

{#if backgroundModalOpen}
  <ChatBackgroundModal
    current={chatAppearance.background}
    customImage={chatAppearance.customImage}
    onSelectPreset={onGlobalBackgroundPreset}
    onUploadImage={onGlobalBackgroundFile}
    onClose={() => (backgroundModalOpen = false)}
  />
{/if}

{#if securityAction}
  <SecurityConfirmation action={securityAction} onDone={finishConfirmation} />
{/if}

<style>
  .quick-reaction-trigger {
    position: relative;
  }
  .quick-reaction-btn {
    font-size: 1.3rem;
    line-height: 1;
    padding: 0.4rem 0.7rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .quick-reaction-popover {
    position: absolute;
    top: 100%;
    left: 0;
    margin-top: 0.4rem;
    z-index: 10;
  }
  .accent-swatches {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .accent-swatch {
    width: 28px;
    height: 28px;
    border-radius: var(--radius-round);
    border: 2px solid transparent;
    padding: 0;
    cursor: pointer;
  }
  .accent-swatch.active {
    border-color: var(--text);
  }
  .accent-swatches input[type='color'] {
    width: 28px;
    height: 28px;
    padding: 0;
    border-radius: var(--radius-round);
    overflow: hidden;
  }
  .session-row {
    align-items: center;
    gap: var(--space-3);
  }
  .session-info {
    flex: 1;
    gap: 0.1rem;
  }
  .modal-overlay {
    align-items: flex-start;
    overflow-y: auto;
    padding: var(--space-6) var(--space-4);
  }
  .settings-modal {
    display: grid;
    grid-template: auto auto minmax(0, 1fr) / minmax(0, 1fr);
    width: min(100%, 58rem);
    max-height: calc(var(--app-height) - 3rem);
    min-width: 0;
    background: var(--bg);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-lg);
    margin: 0 auto;
    overflow: hidden;
  }
  .settings-heading {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.45rem 0.8rem;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .settings-content {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    min-width: 0;
    overflow-y: auto;
    padding: 0.9rem;
  }
  .settings-heading h1 { margin: 0; font-size: 1.25rem; }
  .settings-content > .card { box-shadow: none; padding: 1rem; flex-shrink: 0; }
  .settings-content > .card h3 { margin-block: 0; font-size: 1rem; }
  .settings-content > .card p.hint { margin: 0; line-height: 1.4; }
  .settings-nav {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    border-bottom: 1px solid var(--border);
  }
  .settings-tabs {
    flex: 1;
    min-width: 0;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .settings-tabs-inner {
    display: flex;
    min-width: max-content;
  }
  .settings-nav-arrow { flex: none; }
  .settings-nav-arrow.previous { transform: rotate(90deg); }
  .settings-nav-arrow.next { transform: rotate(-90deg); }
  @media (pointer: coarse) {
    .settings-nav-arrow { display: none; }
  }
  .settings-tab {
    flex-shrink: 0;
    background: transparent;
    border: 0;
    border-bottom: 2px solid transparent;
    border-radius: var(--radius-sm) var(--radius-sm) 0 0;
    padding: 0.65rem 0.75rem;
    font-size: 0.875rem;
    color: var(--text-dim);
    white-space: nowrap;
  }
  .settings-tab:hover { background: var(--surface-2); }
  .settings-tab[aria-current] {
    color: var(--accent-bright);
    border-bottom-color: currentColor;
    font-weight: 600;
  }
  .settings-tab-icon { display: none; }
  @media (min-width: 760px) {
    .settings-modal {
      height: min(45rem, calc(var(--app-height) - 3rem));
      grid-template: auto minmax(0, 1fr) / 14.5rem minmax(0, 1fr);
    }
    .settings-heading { grid-column: 1 / -1; }
    .settings-nav {
      align-items: stretch;
      border-bottom: 0;
      border-right: 1px solid var(--border);
      background: var(--surface);
    }
    .settings-tabs { overflow-y: auto; overflow-x: hidden; }
    .settings-tabs-inner { flex-direction: column; min-width: 0; padding: 0.55rem; }
    .settings-nav-arrow { display: none; }
    .settings-tab {
      display: flex;
      align-items: center;
      gap: 0.6rem;
      padding: 0.65rem 0.55rem;
      min-height: 2.8rem;
      border: 0;
      border-radius: var(--radius-md);
      text-align: left;
    }
    .settings-tab-icon { display: grid; place-items: center; }
    .settings-tab[aria-current] { background: var(--surface-2); }
  }
  @media (max-width: 520px) {
    .modal-overlay { padding: 0; }
    .settings-modal { height: var(--app-height); max-height: none; border-radius: 0; }
    .settings-content { padding: 0.6rem; }
  }
  .profile-row {
    justify-content: flex-start;
    align-items: center;
    gap: var(--space-4);
  }
  #bio {
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.6em 0.8em;
    width: 100%;
    resize: vertical;
    font: inherit;
    color: var(--text);
    transition: border-color 120ms ease;
  }
  #bio:focus {
    outline: none;
    border-color: var(--accent);
  }
  .bio-counter {
    align-self: flex-end;
    font-size: 0.78rem;
    color: var(--text-dim);
  }
  .bio-counter-full {
    color: var(--danger);
  }
  .avatar-strip {
    display: flex;
    gap: var(--space-3);
    overflow-x: auto;
    padding: 0.5rem 0.25rem 0.75rem;
  }
  .avatar-strip-item {
    position: relative;
    flex-shrink: 0;
    cursor: grab;
    transition: transform 0.12s ease;
  }
  .avatar-strip-item:active {
    cursor: grabbing;
  }
  .avatar-strip-item.dragging {
    transform: scale(1.08);
    opacity: 0.9;
    z-index: 5;
    box-shadow: var(--shadow-md);
    border-radius: var(--radius-round);
  }
  .avatar-strip-item.drag-over .avatar-strip-thumb {
    border-color: var(--accent);
    transform: scale(1.08);
  }
  .avatar-strip-thumb {
    width: 56px;
    height: 56px;
    border-radius: var(--radius-round);
    overflow: hidden;
    padding: 0;
    border: 2px solid transparent;
    cursor: pointer;
    transition: border-color 0.12s ease, transform 0.12s ease;
  }
  .avatar-strip-thumb:hover {
    border-color: var(--accent);
  }
  .avatar-strip-thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .avatar-strip-remove {
    position: absolute;
    top: -4px;
    right: -4px;
    width: 18px;
    height: 18px;
    min-width: 18px;
    background: var(--danger);
    color: white;
    border-radius: var(--radius-round);
  }
  .avatar-strip-add {
    flex-shrink: 0;
    width: 56px;
    height: 56px;
    border-radius: var(--radius-round);
    border: 1px dashed var(--border);
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    color: var(--text-dim);
  }
  .avatar-strip-add:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .avatar-upload-wrap {
    position: relative;
    flex-shrink: 0;
  }
  .avatar-upload {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-1);
    cursor: pointer;
  }
  .avatar-upload :global(.avatar-circle) {
    font-size: 4.5rem;
  }
  .avatar-upload-hint {
    font-size: 0.75rem;
    color: var(--text-dim);
  }
  .avatar-remove {
    position: absolute;
    top: -0.25rem;
    right: -0.25rem;
    width: 1.6rem;
    height: 1.6rem;
    border: 2px solid var(--bg);
  }
  .permission-buttons {
    display: flex;
    gap: var(--space-3);
  }
</style>
