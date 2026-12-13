const labels = { info: '提示', warning: '预警', critical: '严重' } as const
export type AlarmSeverity = keyof typeof labels

export function isAlarmSeverity(value: unknown): value is AlarmSeverity {
  return typeof value === 'string' && Object.hasOwn(labels, value)
}

export function alarmSeverityLabel(value: unknown): string {
  return isAlarmSeverity(value) ? labels[value] : '等级未知'
}
