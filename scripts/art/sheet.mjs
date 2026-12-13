// node scripts/art/sheet.mjs dark|light > sheet.html : contact sheet of every hero (open in a browser or shoot with shots.mjs)
import fs from 'fs'; import path from 'path'
import { DIORAMAS } from './dio.mjs'
const th = process.argv[2] || 'dark', root = path.resolve(import.meta.dirname, '../..')
const css = fs.readFileSync(path.join(root, 'site/src/iso.css'), 'utf8')
const v = th === 'dark' ? '--lane-rust:#ff7a3d;--lane-go:#2fd0e8;--lane-php:#a78bfa;--signal-ink:#c6ff3d;--edge:#343840;--muted-foreground:#8a8f99;--foreground:#ececef;--card:#0d0e10;--bg:#08090a;--destructive:#ff6b5e;--warn:#ffb224' : '--lane-rust:#c2410c;--lane-go:#0e7490;--lane-php:#6d4fd6;--signal-ink:#3f6b00;--edge:#b9b8af;--muted-foreground:#565a63;--foreground:#0b0c0e;--card:#fff;--bg:#f3f3f0;--destructive:#c0392b;--warn:#a55f00'
process.stdout.write(`<html data-theme="${th}"><body style="margin:0;background:var(--bg);${v};display:grid;grid-template-columns:repeat(3,480px);gap:1px"><style>${css}</style>${Object.entries(DIORAMAS).map(([k, s]) => `<div style="background:var(--card)">${s.replace('<svg ', '<svg style="width:480px;display:block" ')}</div>`).join('')}</body></html>`)
