<script setup lang="ts">
// 设备视图：按测点 device_label 聚合出的只读设备列表 + 设备下测点。
// 不新增独立设备实体；标签维护入口在测点管理（新建/编辑抽屉与批量工具栏）。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {channelReturnLink,type ChannelReturn} from '../../connections/connectionWorkspace'
import { request, type Connection, type DeviceLabel, type Page, type Point } from '../../../shared/api/client'
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import {
  DEVICES_PAGE_SIZE, DEVICE_POINTS_PAGE_SIZE,
  devicesQuery, devicePointsQuery, pageInfo,
  validateSearchTerm, findDevice, deviceSummary, type DeviceSort,
} from '../devicesView'

const props=defineProps<{channelContext?:ChannelReturn}>()
const returnToChannel=computed(()=>channelReturnLink(props.channelContext))
const devices = ref<DeviceLabel[]>([])
const devicesTotal = ref(0)
const devicePage = ref(1)
const deviceSearchInput = ref('')
const deviceSearchApplied = ref('')
// A pending filter still shows the previous total. Never paginate that old
// result and let the delayed search reset a user who already moved on.
const deviceSearchPending = ref(false)
const deviceSort = ref<DeviceSort>('label')
const devicesLoading = ref(false)
const devicesError = ref('')
const selectedLabel = ref('')
const selectedDevice = ref<DeviceLabel | null>(null)
const missingLabel = ref('')
const explainOpen = ref(false)
const connections = ref<Connection[]>([])
const points = ref<Point[]>([])
const pointsTotal = ref(0)
const pointsPage = ref(1)
const pointsLoading = ref(false)
const pointsError = ref<{ message: string; page: number } | null>(null)
const pointsLoaded = ref(false)
const pointsRequestedPage = ref(1)
const error = ref('')
const busy = ref(false)
let searchTimer: ReturnType<typeof setTimeout> | undefined
let devicesSeq = 0
let pointsSeq = 0
let disposed = false
let deviceRequest: AbortController | undefined
let pointsRequest: AbortController | undefined

const devicesInfo = computed(() => pageInfo(devicesTotal.value, devicePage.value, DEVICES_PAGE_SIZE))
const selected = computed<DeviceLabel | null>(() => findDevice(devices.value, selectedLabel.value) ?? selectedDevice.value)
const pointsInfo = computed(() => pageInfo(pointsTotal.value, pointsPage.value, DEVICE_POINTS_PAGE_SIZE))

function formatUpdated(stamp?: number) { return stamp ? formatInZone(stamp, configuredTimeZone.value) : '—' }
function connName(id: string) { return connections.value.find(c => c.id === id)?.name || (id ? id.slice(0, 8) : '—') }
const errorText = (e: unknown) => e instanceof Error ? e.message : '请求失败'

async function loadDevices() {
  if (disposed) return
  const seq = ++devicesSeq
  deviceRequest?.abort()
  const controller = deviceRequest = new AbortController()
  const page = devicePage.value
  devices.value = []
  devicesLoading.value = true
  devicesError.value = ''
  try {
    const result = await request<Page<DeviceLabel>>(devicesQuery({ q: deviceSearchApplied.value, page, sort: deviceSort.value }), 'GET', undefined, controller.signal)
    if (seq !== devicesSeq) return
    devicesTotal.value = Number(result?.total) || 0
    if (page > devicesInfo.value.pageCount) {
      devicePage.value = devicesInfo.value.pageCount
      return loadDevices()
    }
    devices.value = Array.isArray(result?.items) ? result.items : []
    // 搜索和翻页不代表已选标签被删除；以该标签的点位查询为准。
    const found = findDevice(devices.value, selectedLabel.value)
    if (found) selectedDevice.value = found
  } catch (e) {
    if (seq === devicesSeq) devicesError.value = errorText(e)
  } finally {
    if (seq === devicesSeq) devicesLoading.value = false
  }
}

async function loadPoints(page = pointsPage.value) {
  const label = selectedLabel.value
  if (disposed || !label) return
  const seq = ++pointsSeq
  pointsRequest?.abort()
  const controller = pointsRequest = new AbortController()
  const current = () => seq === pointsSeq && selectedLabel.value === label && !controller.signal.aborted
  pointsLoading.value = true
  pointsRequestedPage.value = page
  pointsError.value = null
  try {
    const result = await request<Page<Point>>(devicePointsQuery(label, { page, pageSize: DEVICE_POINTS_PAGE_SIZE }), 'GET', undefined, controller.signal)
    if (!current()) return
    if (!result || !Array.isArray(result.items) || !Number.isSafeInteger(result.total) || result.total < 0) throw Error('测点分页响应无效')
    if (!result.total) {
      missingLabel.value = label
      selectedLabel.value = ''
      selectedDevice.value = null
      return
    }
    const info = pageInfo(result.total, page, DEVICE_POINTS_PAGE_SIZE)
    if (page > info.pageCount) {
      void loadPoints(info.pageCount)
      return
    }
    points.value = result.items
    pointsTotal.value = result.total
    pointsPage.value = page
    pointsLoaded.value = true
  } catch (e) {
    if (current()) pointsError.value = { message: errorText(e), page }
  } finally {
    if (seq === pointsSeq) pointsLoading.value = false
  }
}
function retryPoints() { if (!pointsLoading.value && pointsError.value) void loadPoints(pointsError.value.page) }

function onSearchInput(event: Event) {
  deviceSearchInput.value = (event.target as HTMLInputElement).value
  if (searchTimer) clearTimeout(searchTimer)
  deviceSearchPending.value = true
  searchTimer = setTimeout(() => {
    searchTimer = undefined
    deviceSearchPending.value = false
    const checked = validateSearchTerm(deviceSearchInput.value)
    if (!checked.ok) { error.value = checked.error; return }
    error.value = ''
    deviceSearchApplied.value = checked.term
    devicePage.value = 1
    void loadDevices()
  }, 250)
}

async function selectDevice(label: string) {
  if (selectedLabel.value === label) return
  selectedDevice.value = findDevice(devices.value, label)
  missingLabel.value = ''
  selectedLabel.value = label
  pointsPage.value = 1
  points.value = []
  pointsTotal.value = 0
  pointsLoaded.value = false
  await loadPoints()
}

async function changePointsPage(delta: number) {
  const next = Math.min(pointsInfo.value.pageCount, Math.max(1, pointsInfo.value.page + delta))
  if (pointsLoading.value || pointsError.value || next === pointsPage.value) return
  await loadPoints(next)
}

function changeDevicePage(delta: number) {
  if (deviceSearchPending.value || devicesLoading.value || devicesError.value) return
  const next = Math.min(devicesInfo.value.pageCount, Math.max(1, devicesInfo.value.page + delta))
  if (next === devicePage.value) return
  devicePage.value = next
  void loadDevices()
}

function onSortChange(event: Event) {
  deviceSort.value = (event.target as HTMLSelectElement).value === 'points' ? 'points' : 'label'
  devicePage.value = 1
  void loadDevices()
}

async function refresh() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await loadDevices()
    if (selectedLabel.value) await loadPoints()
  } finally {
    busy.value = false
  }
}

onMounted(async () => {
  try {
    // 连接名只用于右侧“连接”列的易读展示；读取失败时回退为连接 ID 前缀。
    const result = await request<Page<Connection>>('/connections?page=1&pageSize=200')
    connections.value = Array.isArray(result?.items) ? result.items : []
  } catch { connections.value = [] }
  await loadDevices()
})
onUnmounted(() => {
  disposed = true
  devicesSeq++
  pointsSeq++
  deviceRequest?.abort()
  pointsRequest?.abort()
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<template>
  <div class="page page-fixed devices-page">
    <div class="page-head">
      <div class="device-title">
        <h1>设备视图</h1>
        <router-link class="text-button" :to="returnToChannel">通道视图</router-link>
      </div>
      <div class="page-head-actions">
        <button class="outline" :disabled="busy || devicesLoading" @click="refresh">{{ busy || devicesLoading ? '读取中…' : '刷新' }}</button>
        <button class="outline" :aria-expanded="explainOpen" @click="explainOpen = !explainOpen">设备标签说明</button>
        <router-link class="outline link-button" to="/points">在测点管理中维护标签</router-link>
      </div>
    </div>
    <div v-if="error" class="alert error" role="alert">{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>
    <div v-if="explainOpen" class="alert warning" role="note">
      设备标签说明：设备不是独立实体，而是按未归档测点的 device_label 聚合出的只读视图；右侧测点仍存放在“测点管理”。
      新建测点、编辑测点或测点批量工具栏都可以设置设备标签，留空会清除标签（测点本身保留，只是不再出现在设备视图）。
    </div>
    <div class="split">
      <aside class="pane-tree" aria-label="设备列表">
        <div class="pane-head"><strong>设备</strong><span v-if="!deviceSearchPending && !devicesLoading && !devicesError" class="sub">共 {{ devicesTotal }} 个</span></div>
        <div style="padding: 8px 10px 0; display: flex; flex-direction: column; gap: 6px">
          <input :value="deviceSearchInput" class="search" style="width: 100%; min-width: 0" maxlength="120" aria-label="搜索设备标签" placeholder="搜索设备标签" @input="onSearchInput">
          <select :value="deviceSort" @change="onSortChange" aria-label="设备排序" style="width: 100%">
            <option value="label">按设备标签排序</option>
            <option value="points">按测点数排序</option>
          </select>
        </div>
        <div class="pane-body">
          <p v-if="devicesError" class="empty">设备列表读取失败：{{ devicesError }} <button type="button" class="text-button" @click="loadDevices">重试</button></p>
          <p v-else-if="!devices.length" class="empty">{{ devicesLoading ? '正在读取…' : deviceSearchApplied ? '没有匹配的设备' : '暂无设备，请先设置设备标签' }}</p>
          <template v-else>
            <button v-for="device in devices" :key="device.label" type="button" :aria-pressed="selectedLabel === device.label" class="tree-row" style="display: block; text-align: left; padding: 7px 8px" :class="{ active: selectedLabel === device.label }" @click="selectDevice(device.label)">
              <span style="display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap">{{ device.label }}</span>
              <span class="sub" style="display: block">{{ deviceSummary(device) }} · 更新 {{ formatUpdated(device.lastUpdatedMs) }}</span>
            </button>
          </template>
        </div>
        <div class="pager device-pages" :aria-busy="deviceSearchPending || devicesLoading">
          <span v-if="!deviceSearchPending && !devicesLoading && !devicesError">{{ devicesInfo.page }} / {{ devicesInfo.pageCount }}</span>
          <button class="outline" title="上一页" aria-label="上一页" :disabled="deviceSearchPending || devicesLoading || !!devicesError || !devicesInfo.hasPrev" @click="changeDevicePage(-1)">‹</button>
          <button class="outline" title="下一页" aria-label="下一页" :disabled="deviceSearchPending || devicesLoading || !!devicesError || !devicesInfo.hasNext" @click="changeDevicePage(1)">›</button>
        </div>
      </aside>
      <div class="pane-main">
        <section v-if="selected" class="panel flush" style="flex: 1; min-height: 0; display: flex; flex-direction: column">
          <div class="panel-head" style="padding: 12px 16px; margin: 0; border-bottom: 1px solid var(--c-line)">
            <div>
              <h2>{{ selected.label }}</h2>
              <p class="sub">{{ deviceSummary(selected) }} · 最近更新 {{ formatUpdated(selected.lastUpdatedMs) }}</p>
            </div>
            <div class="panel-tools">
              <button class="outline" :disabled="pointsLoading" @click="loadPoints()">{{ pointsLoading ? '读取中…' : '刷新测点' }}</button>
            </div>
          </div>
          <div v-if="pointsError" class="alert error" style="margin: 10px 16px 0" role="alert">
            第 {{ pointsError.page }} 页测点读取失败：{{ pointsError.message }}<template v-if="pointsLoaded">；当前仍显示第 {{ pointsPage }} 页的上次成功结果。</template>
            <button type="button" class="text-button" @click="retryPoints">重试</button>
          </div>
          <p v-else-if="pointsLoading && pointsLoaded" class="sub" style="margin: 10px 16px 0" role="status">正在读取第 {{ pointsRequestedPage }} 页，当前仍显示第 {{ pointsPage }} 页。</p>
          <div class="table-wrap" style="border: 0; border-radius: 0; flex: 1; min-height: 0">
            <table aria-label="所选设备的测点" :aria-busy="pointsLoading">
              <thead><tr><th>代码</th><th>名称</th><th>连接</th><th>类型</th><th>单位</th><th>状态</th></tr></thead>
              <tbody>
                <tr v-for="point in points" :key="point.id">
                  <td class="mono">{{ point.code }}</td>
                  <td>{{ point.name }}</td>
                  <td>{{ connName(point.connectionId) }}</td>
                  <td>{{ point.type }}</td>
                  <td>{{ point.unit || '—' }}</td>
                  <td><span :class="point.enabled ? 'tag good' : 'tag'">{{ point.enabled ? '启用' : '停用' }}</span></td>
                </tr>
                <tr v-if="!points.length"><td colspan="6" class="empty">{{ pointsLoading ? '正在读取…' : pointsError ? '测点读取失败' : '该设备暂无测点' }}</td></tr>
              </tbody>
            </table>
          </div>
          <div class="pager" style="padding: 8px 16px; border-top: 1px solid var(--c-line)">
            <span v-if="pointsLoaded">第 {{ pointsInfo.page }} / {{ pointsInfo.pageCount }} 页 · 共 {{ pointsTotal }} 个测点</span>
            <button class="outline" :disabled="pointsLoading || !!pointsError || !pointsLoaded || !pointsInfo.hasPrev" @click="changePointsPage(-1)">上一页测点</button>
            <button class="outline" :disabled="pointsLoading || !!pointsError || !pointsLoaded || !pointsInfo.hasNext" @click="changePointsPage(1)">下一页测点</button>
          </div>
        </section>
        <section v-else class="panel">
          <div class="panel-head"><div><h2>设备详情</h2><p class="sub">左侧选择设备查看其测点；按相同设备标签聚合，不是独立设备台账。</p></div></div>
          <p v-if="missingLabel" class="empty" role="status">原标签「{{ missingLabel }}」已无关联测点，请重新选择设备。</p>
          <p v-else class="empty">{{ devicesLoading ? '正在读取设备…' : devicesError ? '设备列表读取失败' : devicesTotal ? '选择左侧设备查看测点' : '暂无设备：请先在测点管理中为测点设置设备标签' }}</p>
        </section>
      </div>
    </div>
  </div>
</template>
