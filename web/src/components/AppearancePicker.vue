<script setup lang="ts">
import { chooseAppearance, designs, displayMode, initial, modes, preference, savedLocally } from '../shared/presentation/appearance'
defineProps<{ position: 'login' | 'top' | 'editor' }>()
</script>

<template>
  <div class="appearance-picker" :class="'appearance-' + position">
    <button type="button" class="appearance-open" aria-label="外观设置" title="外观设置" popovertarget="appearance-menu">
      <svg aria-hidden="true" viewBox="0 0 24 24" width="19" height="19">
        <path d="M12 3a9 9 0 1 0 0 18c1.6 0 2.1-1.4 1.4-2.5l-.5-.8c-.8-1.4.1-3 1.6-3H17c3 0 4-2.1 4-4.2C21 6.4 17 3 12 3Z"/>
        <g fill="currentColor" stroke="none"><circle cx="7" cy="12" r="1.4"/><circle cx="10" cy="8" r="1.4"/><circle cx="15.2" cy="8" r="1.4"/><circle cx="17" cy="11.5" r="1.1"/></g>
      </svg>
    </button>
    <section id="appearance-menu" popover="auto" role="dialog" aria-label="界面外观">
      <header>
        <strong>界面外观</strong>
        <button class="text-button" type="button" @click="chooseAppearance(initial)">恢复默认</button>
        <button class="appearance-close" type="button" aria-label="关闭外观设置" popovertarget="appearance-menu" popovertargetaction="hide">
          <svg viewBox="0 0 20 20" width="16" height="16" aria-hidden="true"><path d="m5 5 10 10M5 15 15 5"/></svg>
        </button>
      </header>
      <fieldset>
        <legend>明暗模式</legend>
        <div class="appearance-modes">
          <label v-for="item in modes" :key="item.id">
            <input type="radio" name="appearance-mode" :value="item.id" :checked="preference.mode === item.id"
              @change="chooseAppearance({ design: preference.design, mode: item.id })">
            <span>
              <svg viewBox="0 0 20 20" width="15" height="15" aria-hidden="true">
                <template v-if="item.id === 'light'"><circle cx="10" cy="10" r="4"/><path d="M10 1v2m0 14v2M1 10h2m14 0h2M3.6 3.6 5 5m10 10 1.4 1.4M3.6 16.4 5 15M15 5l1.4-1.4"/></template>
                <path v-else-if="item.id === 'dark'" d="M16.7 12.5A7.4 7.4 0 0 1 7.5 3.3a7.2 7.2 0 1 0 9.2 9.2Z"/>
                <path v-else d="M2 3h16v11H2ZM7 17h6m-3-3v3"/>
              </svg>{{ item.name }}
            </span>
          </label>
        </div>
      </fieldset>
      <fieldset>
        <legend>主题风格</legend>
        <label v-for="item in designs" :key="item.id" class="appearance-option">
          <input type="radio" name="appearance-design" :aria-label="item.name" :value="item.id" :checked="preference.design === item.id"
            @change="chooseAppearance({ design: item.id, mode: preference.mode })">
          <span class="appearance-row">
            <span class="sample" :data-swatch="item.id" aria-hidden="true"><i/><i/><i/></span>
            <span class="caption"><b>{{ item.name }}</b><small>{{ item.detail }}</small></span>
            <svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true"><path d="m4 10 4 4 8-9"/></svg>
          </span>
        </label>
      </fieldset>
      <footer role="status">{{ displayMode === 'dark' ? '夜间' : '日间' }} · {{ savedLocally ? '在此浏览器中生效' : '浏览器未允许保存，仅当前页面生效' }}</footer>
    </section>
  </div>
</template>

<style scoped>
.appearance-picker { flex: none; display: inline-flex; align-items: center; }
.appearance-login { position: absolute; right: 20px; top: 18px; z-index: 3; color: var(--c-text); }
.appearance-open, .appearance-close { width: 36px; height: 36px; flex: none; padding: 0; border-radius: var(--radius); border: 0; color: inherit; background: transparent; display: grid; place-items: center; }
.appearance-login .appearance-open { background: var(--c-panel); border: 1px solid var(--c-line); box-shadow: var(--shadow); }
.appearance-editor .appearance-open { width: 28px; height: 28px; }
.appearance-open:hover, .appearance-picker:has(:popover-open) .appearance-open { background: var(--ui-nav-hover); color: var(--ui-chrome); }
.appearance-picker svg { fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; }
#appearance-menu { position: fixed; inset: 58px 12px auto auto; margin: 0; width: min(336px, calc(100vw - 24px)); max-height: calc(100dvh - 72px);
  overflow: auto; border: 1px solid var(--c-line-strong); border-radius: var(--radius-lg); box-shadow: var(--ui-floating);
  padding: 16px; background: var(--c-panel); color: var(--c-text); font: 14px/1.45 var(--font); text-align: left; white-space: normal; }
#appearance-menu header { display: flex; align-items: center; gap: 10px; }
#appearance-menu header strong { margin-right: auto; font: 700 17px/1.4 var(--ui-heading); }
#appearance-menu header .text-button { font-size: 12px; }
.appearance-close { width: 28px; height: 28px; }
.appearance-close:hover { background: var(--c-fill); }
#appearance-menu fieldset { min-width: 0; padding: 0; border: 0; margin: 14px 0 0; }
#appearance-menu legend { color: var(--c-text-2); font-weight: 600; font-size: 12px; padding: 0; margin-bottom: 7px; }
#appearance-menu label { display: block; position: relative; margin: 0; cursor: pointer; }
#appearance-menu input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; cursor: pointer; z-index: 1; }
.appearance-modes { display: grid; grid-template-columns: 1fr 1fr 1.25fr; padding: 3px; gap: 2px; background: var(--c-fill); border-radius: var(--radius); }
.appearance-modes span { display: flex; align-items: center; justify-content: center; gap: 5px; height: 32px; border-radius: var(--radius); font-size: 13px; }
.appearance-modes input:checked + span { color: var(--c-primary); background: var(--c-panel); box-shadow: var(--shadow); font-weight: 650; }
.appearance-row { display: flex; align-items: center; gap: 12px; border: 1px solid transparent; border-radius: var(--radius); padding: 8px 9px; }
.appearance-row .caption { flex: 1; min-width: 0; }
.appearance-row small { display: block; font-size: 12px; color: var(--c-muted); }
.appearance-row svg { visibility: hidden; color: var(--c-primary); stroke-width: 2.4; }
.appearance-option + .appearance-option { margin-top: 3px !important; }
.appearance-option input:checked + span { background: var(--c-primary-soft); border-color: var(--c-primary); }
.appearance-option input:checked + span svg { visibility: visible; }
#appearance-menu input:focus-visible + span { outline: 2px solid var(--c-primary); outline-offset: 2px; }
#appearance-menu label:hover input:not(:checked) + span { background: var(--c-panel-2); }
#appearance-menu footer { border-top: 1px solid var(--c-line); margin-top: 12px; padding-top: 10px; font-size: 12px; color: var(--c-muted); }
.sample { width: 46px; height: 32px; flex: none; overflow: hidden; display: grid; grid-template-columns: 11px 1fr; grid-template-rows: 8px 1fr;
  background: var(--sample-surface); border: 1px solid var(--sample-nav); border-radius: var(--sample-radius); }
.sample i:first-child { grid-column: span 2; background: var(--sample-nav); }
.sample i:nth-child(2) { background: var(--sample-nav); opacity: .85; }
.sample i:last-child { margin: 5px 4px; border-top: 5px solid var(--sample-action); border-bottom: 2px solid var(--sample-action); }
@media (max-height: 540px) { #appearance-menu { inset: 8px 8px auto auto; max-height: calc(100dvh - 16px); } }
</style>
