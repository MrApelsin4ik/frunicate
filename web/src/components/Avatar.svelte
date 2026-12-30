<script lang="ts">
  import { avatarColor, initial } from '../lib/avatar'

  let {
    username,
    displayName,
    src,
  }: {
    username: string
    displayName: string
    src?: string
  } = $props()
</script>

<span class="avatar-circle" style={src ? undefined : `background: ${avatarColor(username)}`}>
  {#if src}
    <img {src} alt={displayName} />
  {:else}
    <span class="avatar-letter">{initial(displayName)}</span>
  {/if}
</span>

<style>
  /* Optically centers the initial -- most glyphs sit a little low within
     their line box, this nudges it back up. em-based (not a fixed px) so
     the correction scales with the avatar's own font-size instead of
     over- or under-shooting at the different sizes used around the app
     (header trigger, tile fallback, profile upload, etc). */
  .avatar-letter {
    transform: translateY(-0.08em);
  }
</style>
