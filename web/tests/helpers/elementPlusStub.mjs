// The lightweight in-memory Vue renderer does not implement browser layout or
// CSS. Pagination interactions are exercised in the real browser E2E suite.
export const elementPlusStub = {
  name: 'element-plus-dom-stub',
  setup(build) {
    build.onResolve({filter: /^element-plus\//}, args => ({path: args.path, namespace: 'element-stub'}))
    build.onLoad({filter: /.*/, namespace: 'element-stub'}, args => ({
      contents: args.path.includes('config-provider')
        ? 'export const ElConfigProvider = { props: ["locale"], render() { return this.$slots.default?.() } }'
        : args.path.includes('input-number/index')
          ? 'export const ElInputNumber = { render() { return null } }'
        : args.path.includes('empty/index')
          ? 'export const ElEmpty = { props: ["description"], render() { return this.description } }'
        : args.path.includes('pagination/index')
          ? 'export const ElPagination = { inheritAttrs: false, render() { return null } }'
          : args.path.includes('locale') ? 'export default {}' : 'export {}',
      loader: 'js',
    }))
  },
}
