<script setup lang="ts">
import { useSettingsState } from './systemSettingsState'
import { formatDate } from './format'
import { zoneLabel } from '../../shared/time/time'

const { generalForm, saved, status, loading, readError, updatedAt, busy, messages, clearMessage, refresh, saveTimezone } = useSettingsState()
</script>

<template>
  <div class="settings-section general-settings">
    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>时区</h2>
          <p class="sub">历史趋势和操作日志按此时区显示，保存后立即生效。</p>
        </div>
        <span class="tag">{{ saved.version ? '设置版本 v'+saved.version : '默认配置' }}</span>
      </div>
      <p v-if="readError" class="alert error" role="alert">{{ readError }}<template v-if="status">；当前仍显示上次成功读取的状态。</template></p>
      <p v-if="messages.general.error" class="alert error" role="alert">{{ messages.general.error }}</p>
      <p v-if="messages.general.notice" class="alert success">{{ messages.general.notice }}</p>
      <form class="inline-form" @submit.prevent="saveTimezone">
        <label>时区（IANA 名称）<input v-model.trim="generalForm.timezone" required maxlength="64" list="timezone-options" placeholder="Asia/Shanghai"></label>
        <datalist id="timezone-options"><option value="Asia/Shanghai"/><option value="UTC"/><option value="Asia/Singapore"/><option value="Asia/Tokyo"/><option value="Europe/London"/><option value="America/New_York"/></datalist>
        <button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存时区' }}</button>
        <button type="button" class="outline" :disabled="busy || generalForm.timezone===saved.timezone" @click="generalForm.timezone=saved.timezone;clearMessage('general')">取消修改</button>
        <button type="button" class="outline" :disabled="loading" @click="refresh">{{ loading ? '读取中…' : '重新读取' }}</button>
      </form>
      <dl class="kv settings-kv">
        <dt>当前保存值</dt><dd>{{ saved.timezone ? zoneLabel(saved.timezone) : '—' }}</dd>
        <dt>最近读取</dt><dd>{{ formatDate(updatedAt) }}</dd>
      </dl>
    </section>
    <section class="panel">
      <h2>允许配置的范围</h2>
      <nav class="setting-links" aria-label="相关设置">
        <router-link to="/settings/historian"><strong>历史数据库</strong><span>连接、保留天数与诊断</span></router-link>
        <router-link to="/settings/limits"><strong>采集与导入限制</strong><span>归档大小与条目上限</span></router-link>
        <router-link to="/settings/security"><strong>管理员安全</strong><span>修改管理员密码</span></router-link>
      </nav>
    </section>
  </div>
</template>

<style scoped>
.general-settings{display:grid;gap:16px;max-width:1024px}
.general-settings .panel{padding:22px}
.general-settings .inline-form{margin:20px 0;gap:8px}
.general-settings label{flex:1 1 215px;max-width:360px}
.settings-kv{border-top:1px solid var(--c-line);padding-top:14px;margin-bottom:0}
.setting-links{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(210px,100%),1fr));gap:12px;margin-top:14px}
.setting-links a{position:relative;display:grid;gap:4px;border:1px solid var(--c-line);padding:15px 32px 15px 16px;border-radius:7px;text-decoration:none;color:var(--c-text)}
.setting-links a::after{content:"›";position:absolute;right:16px;top:50%;transform:translateY(-50%);color:var(--c-muted);font-size:20px}
.setting-links span{font-size:12px;color:var(--c-muted)}
.setting-links a:hover{background:var(--c-primary-soft);border-color:var(--c-accent);color:var(--c-primary-active)}
</style>
