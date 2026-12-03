// 批量删除各页面中重复的 .page-head 样式块
const fs = require('fs')
const path = require('path')

const viewsDir = path.join(__dirname, '..', 'gfc-client', 'web', 'src', 'views')

function findVueFiles(dir) {
  const files = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      files.push(...findVueFiles(full))
    } else if (entry.name.endsWith('.vue')) {
      files.push(full)
    }
  }
  return files
}

function cleanPageHeadStyle(content) {
  // 匹配 .page-head { ... } 块（多行）
  let result = content.replace(/\.page-head\s*\{[^}]*\}\s*/g, '')
  // 匹配压缩成一行的 .page-head{...}
  result = result.replace(/\.page-head\{[^}]*\}/g, '')
  // 删除紧跟的 h2/h3/p margin 重置（多行格式）
  result = result.replace(/^h2,\s*h3,\s*p\s*\{\s*margin:\s*0\s*;?\s*\}\s*$/gm, '')
  result = result.replace(/^h2,\s*p\s*\{\s*margin:\s*0\s*;?\s*\}\s*$/gm, '')
  // 删除紧跟的 p { margin-top: ...; color: var(--muted); }（多行格式）
  result = result.replace(/^p\s*\{\s*margin-top:\s*\d+px\s*;?\s*color:\s*var\(--muted\)\s*;?\s*\}\s*$/gm, '')
  // 压缩格式: h2,p{margin:0}p{margin-top:4px;color:var(--muted)}
  result = result.replace(/h2,p\{margin:0\}p\{margin-top:4px;color:var\(--muted\)\}/g, '')
  result = result.replace(/h2,h3,p\{margin:0\}p\{margin-top:4px;color:var\(--muted\)\}/g, '')
  // 清理连续空行
  result = result.replace(/\n{3,}/g, '\n\n')
  return result
}

const files = findVueFiles(viewsDir)
let changed = 0

for (const file of files) {
  const content = fs.readFileSync(file, 'utf-8')
  const cleaned = cleanPageHeadStyle(content)
  if (cleaned !== content) {
    fs.writeFileSync(file, cleaned, 'utf-8')
    const rel = path.relative(viewsDir, file)
    console.log(`✓ ${rel}`)
    changed++
  }
}

console.log(`\n共修改 ${changed} 个文件`)
