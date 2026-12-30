<script lang="ts">
  import { tick } from 'svelte'
  import { androidRequest, isAndroidApp } from './lib/android'
  import { authStore } from './lib/stores/auth.svelte'
  import { router } from './lib/stores/router.svelte'
  import { settingsOverlay } from './lib/stores/settingsOverlay.svelte'
  import { lockStore } from './lib/stores/lock.svelte'
  import { chatAppearance } from './lib/stores/chatAppearance.svelte'
  import { chatStore } from './lib/stores/chat.svelte'
  import { toastStore } from './lib/stores/toast.svelte'
  import LoginView from './components/LoginView.svelte'
  import RegisterView from './components/RegisterView.svelte'
  import JoinView from './components/JoinView.svelte'
  import CallView from './components/CallView.svelte'
  import ConferenceInvite from './components/ConferenceInvite.svelte'
  import ConferenceHistory from './components/ConferenceHistory.svelte'
  import PublicRecording from './components/PublicRecording.svelte'
  import ChatView from './components/ChatView.svelte'
  import AdminPanel from './components/AdminPanel.svelte'
  import SettingsPanel from './components/SettingsPanel.svelte'
  import AppHeader from './components/AppHeader.svelte'
  import AppNavigation from './components/AppNavigation.svelte'
  import LiveGeoDevicePrompt from './components/LiveGeoDevicePrompt.svelte'
  import { liveGeo } from './lib/stores/liveGeo.svelte'
  import ToastHost from './components/ToastHost.svelte'
  import DemoBanner from './components/DemoBanner.svelte'
  import IncomingCallOverlay from './components/IncomingCallOverlay.svelte'
  import MediaLightbox from './components/MediaLightbox.svelte'
  import LockScreen from './components/LockScreen.svelte'
  import MiniAudioPlayer from './components/MiniAudioPlayer.svelte'

  authStore.init()
  chatAppearance.apply()

  $effect(() => {
    if (!isAndroidApp || authStore.status !== 'ready') return
    void tick().then(() => androidRequest('appReady', {}, 1000))
  })

  const segments = $derived(router.segments)

  // Backward compat for old #/settings links/bookmarks -- settings is now
  // an overlay, not a route (see settingsOverlay.svelte.ts), so redirect
  // into that instead of dead-ending on a route no branch below handles.
  $effect(() => {
    if (segments[0] === 'settings') {
      settingsOverlay.show()
      router.navigate('#/')
    }
  })

  $effect(() => {
    if (segments[0] !== 'chat' || segments[1] !== 'id' || !authStore.user) return
    const id = Number(segments[2])
    const currentHash = router.hash
    void chatStore.loadChats().then(() => {
      if (router.hash !== currentHash) return
      const chat = chatStore.chats.find(item => item.id === id)
      if (chat?.peer) router.navigate(`#/chat/${chat.peer.username}${chat.type === 'direct_secret' ? '/secret' : ''}`)
      else if (chat?.type === 'conference' && chat.conferenceRoomCode) router.navigate(`#/chat/c/${chat.conferenceRoomCode}`)
      else if (chat?.type === 'saved') router.navigate('#/chat/saved')
      else router.navigate(chat ? `#/chat/g/${id}` : '#/chat')
    }).catch(() => {
      if (router.hash === currentHash) router.navigate('#/chat')
    })
  })

  // "#/add/{username}" is what a scanned/opened QR contact-share link
  // points at (see QrShareModal) -- add the contact and land on the chat.
  let handledAddLink: string | undefined
  $effect(() => {
    if (segments[0] !== 'add' || !segments[1] || !authStore.user) return
    const uname = decodeURIComponent(segments[1])
    if (handledAddLink === uname) return
    handledAddLink = uname
    if (uname === authStore.user.username) {
      toastStore.show({ title: 'Это ваш собственный код', body: '' })
      router.navigate('#/chat')
      return
    }
    void chatStore
      .addContact(uname)
      .then(() => {
        toastStore.show({ title: 'Контакт добавлен', body: uname })
        router.navigate(`#/chat/${uname}`)
      })
      .catch(() => {
        toastStore.show({ title: 'Пользователь не найден', body: uname })
        router.navigate('#/chat')
      })
  })

  let lockChecked = false
  $effect(() => {
    if (authStore.user && !lockChecked) {
      lockChecked = true
      lockStore.checkOnBoot()
    }
  })

  // checkOnBoot only fires once at load -- this re-checks the idle timeout
  // periodically so a timed auto-lock mode ('1m'/'5m'/'15m') actually locks
  // the screen while the tab stays open, not just on the next reload.
  $effect(() => {
    if (!authStore.user) return
    const interval = setInterval(() => lockStore.checkIdle(), 5000)
    return () => clearInterval(interval)
  })

  $effect(() => {
    const username = authStore.user?.username
    if (!username || authStore.offline || (!isAndroidApp && lockStore.locked)) return
    void liveGeo.connect(username).catch(() => {})
    const refreshPush = () => void androidRequest('notificationsSync')
    if (isAndroidApp) {
      refreshPush()
      window.addEventListener('frunicate-android-resume', refreshPush)
    }
    return () => {
      liveGeo.disconnect()
      if (isAndroidApp) window.removeEventListener('frunicate-android-resume', refreshPush)
    }
  })

  // Any interaction while unlocked resets the auto-lock idle clock -- no
  // need to throttle writing a timestamp to localStorage on click/keydown.
  function onActivity() {
    lockStore.recordActivity()
  }

  function onContextMenu(event: MouseEvent) {
    if (event.defaultPrevented || !authStore.user || !(event.target instanceof Element)) return
    if (event.target.closest('input, textarea, [contenteditable]:not([contenteditable="false"]), a[href], video[controls], audio[controls]')) return
    if (window.getSelection()?.toString()) return
    event.preventDefault()
  }
</script>

{#if segments[0] === 'recording' && segments[1]}
  {#key segments[1]}<PublicRecording token={segments[1]} />{/key}
{:else if authStore.status === 'loading'}
  <div class="screen"><p class="hint">Загрузка…</p></div>
{:else if !authStore.user}
  <DemoBanner />
  {#if segments[0] === 'register'}
    <RegisterView inviteToken={segments[1]} />
  {:else}
    <LoginView />
  {/if}
{:else if lockStore.locked}
  <LockScreen />
{:else}
  <DemoBanner />
  {#if segments[0] !== 'chat' && !(segments[0] === 'r' && segments[1])}<AppHeader />{/if}
  <LiveGeoDevicePrompt />
  <div class="app-body">
    {#if segments[0] === 'r' && segments[1]}
      {#key segments[1]}
        <CallView roomCode={segments[1]} />
      {/key}
    {:else if segments[0] === 'conference-invite' && segments[1]}
      {#key segments[1]}<ConferenceInvite token={segments[1]} />{/key}
    {:else if segments[0] === 'conference-history'}
      {#key segments.slice(1).join('/')}
        <ConferenceHistory roomInRoute={segments[1]} recordingInRoute={segments[2]} />
      {/key}
    {:else if segments[0] === 'admin' && authStore.user.isAdmin}
      <AdminPanel />
    {:else if segments[0] === 'chat' && segments[1] === 'id'}
      <div class="screen"><p class="hint">Открываем чат…</p></div>
    {:else if segments[0] === 'chat' && segments[1] === 'packs' && segments[2]}
      {#key segments[2]}<ChatView sharedStickerPack={segments[2]} />{/key}
    {:else if segments[0] === 'chat'}
      <ChatView
        conferenceRoomCode={segments[1] === 'c' ? segments[2] : undefined}
        groupChatId={segments[1] === 'g' && segments[2] ? Number(segments[2]) : undefined}
        saved={segments[1] === 'saved'}
        username={['c', 'g', 'saved'].includes(segments[1]) ? undefined : segments[1]}
      />
    {:else if segments[0] === 'add'}
      <div class="screen"><p class="hint">Добавляем контакт…</p></div>
    {:else}
      <JoinView />
    {/if}
  </div>
  {#if settingsOverlay.open}
    <SettingsPanel />
  {/if}
  <AppNavigation />
  <ToastHost />
  <IncomingCallOverlay />
  <MediaLightbox />
  <MiniAudioPlayer />
{/if}

<svelte:window onclick={onActivity} onkeydown={onActivity} oncontextmenu={onContextMenu} />
