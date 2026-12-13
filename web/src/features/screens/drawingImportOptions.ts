export const drawingImportModes = [
  {id:'editable',label:'可编辑图元'},
  {id:'appearance',label:'静态外观'},
  {id:'hybrid',label:'混合（图元与 PNG）'},
] as const
export type DrawingImportMode = typeof drawingImportModes[number]['id']
export const defaultDrawingImportMode:DrawingImportMode = 'editable'
export const drawingImportAccept = '.mgp,.json,.zip'
const formats:Record<string,string> = {mgp:'MGP',json:'JSON / HT',zip:'ZIP'}
export function drawingImportFormat(name:string):string {
  const ext = /\.([^.]+)$/.exec(name.toLowerCase())?.[1]
  return ext ? formats[ext] || '' : ''
}
