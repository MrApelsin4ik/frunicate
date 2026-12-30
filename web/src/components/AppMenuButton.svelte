<script lang="ts">
  import { appNavigation } from '../lib/stores/appNavigation.svelte'
</script>

<button type="button" class="icon-btn ghost app-menu-button" aria-label="Меню Frunicate" title="Меню Frunicate"
  aria-haspopup="dialog" aria-controls="frunicate-navigation" aria-expanded={appNavigation.panel === 'menu'}
  onclick={() => appNavigation.open('menu')}>
  <img src="/favicon.svg" alt="" width="34" height="34" />
</button>

<style>
  .app-menu-button {
    width: 44px;
    height: 44px;
    flex: 0 0 44px;
    border-color: transparent;
  }
</style>
