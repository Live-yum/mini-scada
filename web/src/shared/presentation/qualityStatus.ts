// A data-quality label describes trust, not process state or alarm severity.
const labels={good:'正常',uncertain:'不确定',bad:'无效',stale:'过期',unknown:'未知'} as const
type Quality=keyof typeof labels
const tones={good:'normal',uncertain:'warning',bad:'invalid',stale:'unavailable',unknown:'unavailable'} as const

export function qualityStatus(input:unknown){
 const quality:Quality=typeof input==='string'&&Object.hasOwn(labels,input)?input as Quality:'unknown'
 return {quality,label:labels[quality],tone:tones[quality]}
}
