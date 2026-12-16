// Enforce the dependency direction from both SCADA workspaces to neutral scene code.
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, extname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parse } from 'vue/compiler-sfc'
import ts from 'typescript'

const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const extensions = ['.ts', '.mts', '.tsx', '.js', '.mjs', '.jsx', '.vue']
const toPosix = value => value.split(sep).join('/')
const inside = (file, dir) => file === dir || file.startsWith(dir + '/')
const isApp = file => inside(file, 'app')
const isFeature = file => inside(file, 'features')
const isRuntime = file => inside(file, 'features/runtime')
const isAuthoring = file => inside(file, 'features/screens') || inside(file, 'components/editor') || inside(file, 'components/screens')
const isRenderer = file => inside(file, 'shared/scene/renderer')

function collectFiles(dir, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name)
    if (entry.isDirectory()) collectFiles(full, out)
    else if (extensions.includes(extname(entry.name))) out.push(full)
  }
  return out
}

function importsOf(file) {
  const source = readFileSync(file, 'utf8')
  const found = []
  const add = (specifier, line, eager) => found.push({ specifier, line, eager })
  const inspect = (filename, text, firstLine) => {
    const ast = ts.createSourceFile(filename, text, ts.ScriptTarget.Latest, true)
    function visit(node) {
      let literal, eager = true
      if (ts.isImportDeclaration(node)) {
        literal = node.moduleSpecifier
        const clause = node.importClause
        const named = clause?.namedBindings
        // Only an entirely type-only statement disappears from the entrypoint.
        eager = !clause?.isTypeOnly && !(clause && !clause.name && named && ts.isNamedImports(named)
          && named.elements.length && named.elements.every(item => item.isTypeOnly))
      } else if (ts.isExportDeclaration(node)) {
        literal = node.moduleSpecifier
        const named = node.exportClause
        eager = !node.isTypeOnly && !(named && ts.isNamedExports(named) && named.elements.length
          && named.elements.every(item => item.isTypeOnly))
      } else if (ts.isImportEqualsDeclaration(node) && ts.isExternalModuleReference(node.moduleReference)) {
        literal = node.moduleReference.expression
        eager = !node.isTypeOnly
      } else if (ts.isImportTypeNode(node) && ts.isLiteralTypeNode(node.argument)) {
        literal = node.argument.literal
        eager = false
      } else if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
        literal = node.arguments[0]
        eager = false
      }
      if (literal && ts.isStringLiteralLike(literal)) {
        add(literal.text, firstLine + ast.getLineAndCharacterOfPosition(literal.getStart(ast)).line, eager)
      }
      ts.forEachChild(node, visit)
    }
    visit(ast)
  }
  if (!file.endsWith('.vue')) inspect(file, source, 1)
  else {
    const { descriptor } = parse(source, { filename: file })
    for (const script of [descriptor.script, descriptor.scriptSetup]) {
      if (!script) continue
      if (script.src) add(script.src, script.loc.start.line, true)
      else inspect(file + '.' + (script.lang || 'js'), script.content, script.loc.start.line)
    }
  }
  return found
}

function resolveTarget(src, file, specifier, files) {
  const clean = specifier.split(/[?#]/, 1)[0]
  let path
  if (clean.startsWith('@/')) path = resolve(src, clean.slice(2))
  else if (clean.startsWith('.')) path = resolve(dirname(file), clean)
  else if (clean.startsWith('/src/')) path = resolve(src, clean.slice('/src/'.length))
  else return null
  const base = toPosix(relative(src, path))
  if (base === '..' || base.startsWith('../')) return null
  const scripted = base.replace(/\.(m?js|jsx)$/, '')
  const variants = [base, ...extensions.map(ext => scripted + ext), ...extensions.map(ext => base + '/index' + ext)]
  // Keep the path even when unresolved so direct dependency rules still diagnose it.
  return variants.find(candidate => files.has(candidate)) || base
}

function routeTo(graph, start, forbidden, eagerOnly = false) {
  const queue = [start]
  const previous = new Map([[start, null]])
  for (let index = 0; index < queue.length; index++) {
    for (const edge of graph.get(queue[index]) || []) {
      if ((eagerOnly && !edge.eager) || previous.has(edge.target)) continue
      previous.set(edge.target, edge)
      if (forbidden(edge.target)) {
        const chain = [edge]
        while (chain[chain.length - 1].source !== start) chain.push(previous.get(chain[chain.length - 1].source))
        return chain.reverse()
      }
      queue.push(edge.target)
    }
  }
  return null
}

export function checkFrontendBoundaries(root = webRoot) {
  const src = join(root, 'src')
  const paths = collectFiles(src).sort()
  const files = new Set(paths.map(path => toPosix(relative(src, path))))
  const graph = new Map()
  const violations = []
  function report(rule, chain) {
    const [first] = chain
    violations.push('src/' + first.source + ':' + first.line + ': [' + rule + '] ' + first.specifier +
      ' -> ' + chain.map(edge => edge.target).join(' -> '))
  }
  for (const file of paths) {
    const source = toPosix(relative(src, file))
    const edges = []
    graph.set(source, edges)
    for (const item of importsOf(file)) {
      const target = resolveTarget(src, file, item.specifier, files)
      if (!target) continue
      const edge = { ...item, source, target }
      edges.push(edge)
      if (inside(source, 'shared') && (isFeature(target) || isApp(target))) report('shared-upward', [edge])
      else if (isFeature(source) && isApp(target)) report('features-to-app', [edge])
      else if (isApp(target) && source !== 'main.ts' && !isApp(source)) report('app-entry-only', [edge])
    }
  }
  for (const source of graph.keys()) {
    let rule, forbidden
    if (isRuntime(source)) {
      rule = 'runtime-to-authoring'
      forbidden = file => isAuthoring(file) || isApp(file)
    } else if (isAuthoring(source)) {
      rule = 'authoring-to-runtime'
      forbidden = isRuntime
    } else if (inside(source, 'features/connections')) {
      rule = 'connections-to-published-runtime'
      forbidden = isRuntime
    } else if (isRenderer(source)) {
      rule = 'renderer-to-workspace'
      forbidden = file => isFeature(file) || isAuthoring(file) || isApp(file)
    } else if (source === 'main.ts') {
      // Published /view routes start here too. Initializing app/router before
      // the branch would let hash history rewrite the view token.
      rule = 'view-eager-admin-router'
      forbidden = file => /^app\/router(?:[./]|$)/.test(file)
    } else continue
    const chain = routeTo(graph, source, forbidden, source === 'main.ts')
    if (chain) report(rule, chain)
  }
  return { files: files.size, violations }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const { files, violations } = checkFrontendBoundaries()
  if (violations.length) {
    console.error('前端边界检查失败（扫描 ' + files + ' 个文件）：\n  ' + violations.join('\n  '))
    process.exitCode = 1
  } else console.log('前端边界检查通过：' + files + ' 个文件，0 违规')
}
