// 场景组合矩阵的唯一事实来源。编辑器能力模型（绘制、选择覆盖层、框选/套索命中测试）
// 与运行态场景模型共用这个纯模块，保证编辑器与已发布预览/运行视图对嵌套图元位置的
// 判断永远一致。
//
// 组变换作用于其后代，因此组合矩阵为 root * ... * 直接父级 * 本地矩阵。调用方传入的
// 祖先链以“直接父级在前”的顺序排列（两处父链遍历都天然按此顺序收集）。
export const SCENE_MATRIX_LIMIT = 1e7

export type SceneMatrix6 = [number, number, number, number, number, number]

const bounded = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value) && Math.abs(value) <= SCENE_MATRIX_LIMIT

// validMatrix 与服务器契约一致：6 个有界有限数，不允许 NaN。
export function validMatrix(value: unknown): value is SceneMatrix6 {
  return Array.isArray(value) && value.length === 6 && value.every(bounded)
}

// 标准 2D 仿射矩阵乘法，[a,b,c,d,e,f] 顺序。
export function multiplyMatrix(a: Readonly<SceneMatrix6>, b: Readonly<SceneMatrix6>): SceneMatrix6 {
  return [
    a[0] * b[0] + a[2] * b[1], a[1] * b[0] + a[3] * b[1],
    a[0] * b[2] + a[2] * b[3], a[1] * b[2] + a[3] * b[3],
    a[0] * b[4] + a[2] * b[5] + a[4], a[1] * b[4] + a[3] * b[5] + a[5],
  ]
}

// composeWorldMatrix 将本地矩阵沿祖先链累乘；祖先链必须“直接父级在前”（然后祖父…）。
// 非法或溢出的层级返回 null，而不是静默给出错误位置。
export function composeWorldMatrix(local: unknown, ancestors: unknown[] = []): SceneMatrix6 | null {
  if (!validMatrix(local) || !Array.isArray(ancestors)) return null
  let matrix: SceneMatrix6 = local
  for (const ancestor of ancestors) {
    if (!validMatrix(ancestor)) return null
    matrix = multiplyMatrix(ancestor, matrix)
  }
  return matrix.every(bounded) ? matrix : null
}


// Projection is shared by drawing dependencies, hit calculations and editing.
// Reuse the optional output for large paths instead of allocating per vertex.
export interface ScenePoint { x:number; y:number }
export function projectScenePoint(matrix:Readonly<SceneMatrix6>,x:number,y:number,out:ScenePoint={x:0,y:0}):ScenePoint {
  out.x=matrix[0]*x+matrix[2]*y+matrix[4]
  out.y=matrix[1]*x+matrix[3]*y+matrix[5]
  return out
}

function invertLinear(matrix:Readonly<SceneMatrix6>,x:number,y:number):ScenePoint|null {
  const [a,b,c,d]=matrix
  const scale=Math.max(Math.abs(a),Math.abs(b),Math.abs(c),Math.abs(d))
  const det=a*d-b*c
  if(!Number.isFinite(det)||!scale||Math.abs(det)<=Number.EPSILON*16*scale*scale)return null
  const u=(d*x-c*y)/det, v=(a*y-b*x)/det
  return bounded(u)&&bounded(v)?{x:u,y:v}:null
}

export function unprojectScenePoint(matrix:Readonly<SceneMatrix6>,x:number,y:number):ScenePoint|null {
  return invertLinear(matrix,x-matrix[4],y-matrix[5])
}

// A world-space gesture delta is a vector, not a point: translation must not
// be subtracted when mapping it into a parent's local coordinate basis.
export function sceneLocalDelta(parentWorld:Readonly<SceneMatrix6>,dx:number,dy:number):ScenePoint|null {
  return invertLinear(parentWorld,dx,dy)
}
