// V1 leaf primitives only. Container/group traversal, validated asset URLs,
// editor overrides and concrete engine constructors belong to their adapters.
export type PrimitiveKind = 'rect' | 'ellipse' | 'text' | 'polyline' | 'image'
type PointerPolicy = 'direct' | 'verified-image'
export interface PrimitiveSymbol {
  readonly kind: PrimitiveKind
  readonly pointReference: boolean
  readonly pointerPolicy: PointerPolicy
}

const symbols = Object.freeze({
  rect: Object.freeze({ kind: 'rect', pointReference: true, pointerPolicy: 'direct' }),
  ellipse: Object.freeze({ kind: 'ellipse', pointReference: true, pointerPolicy: 'direct' }),
  text: Object.freeze({ kind: 'text', pointReference: true, pointerPolicy: 'direct' }),
  polyline: Object.freeze({ kind: 'polyline', pointReference: true, pointerPolicy: 'direct' }),
  image: Object.freeze({ kind: 'image', pointReference: false, pointerPolicy: 'verified-image' }),
} satisfies { [Kind in PrimitiveKind]: PrimitiveSymbol & { kind: Kind } })

export const PRIMITIVE_SYMBOLS: readonly PrimitiveSymbol[] = Object.freeze(Object.values(symbols))

export function primitiveSymbol(value: unknown): PrimitiveSymbol | null {
  if (typeof value !== 'string' || !Object.hasOwn(symbols, value)) return null
  return symbols[value as PrimitiveKind]
}
