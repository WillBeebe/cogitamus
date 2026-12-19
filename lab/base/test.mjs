// Exercise the checked-in replay against the actual study, offline with Node.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'

const read = name => readFileSync(new URL(name,import.meta.url),'utf8')
const page = read('index.html')
const study = JSON.parse(read('results.json'))
const lineage = read('lineage.jsonl').trim().split('\n').map(line=>JSON.parse(line))

// Minimal event targets for the one inline script. Missing elements fail fast.
class Element {
  value = ''
  textContent = ''
  children = []
  attrs = {}
  style = {}
  constructor(text='',value='') { this.textContent=text; this.value=value }
  append(...els) { this.children.push(...els) }
  replaceChildren(...els) { this.children=els }
  get firstElementChild() { return this.children[0] }
  setAttribute(name,value) { this.attrs[name]=value }
  focus() {}
  scrollIntoView() {}
}
const elements = new Map()
for (const [,id] of page.matchAll(/\bid="([^"]+)"/g)) {
  assert(!elements.has(id),'Duplicate element '+id)
  elements.set(id,new Element())
}
function $(id) { assert(elements.has(id),'Missing element '+id); return elements.get(id) }
const context = vm.createContext({
  document:{getElementById:$,createElement:()=>new Element()},
  history:{replaceState(){}}, location:{hash:'#turn-65'}, window:{}, Option:Element,
  fetch:async path=>({ok:true,json:async()=>JSON.parse(read(path))}),
  console:{error:e=>{ throw e }}
})
await vm.runInContext(page.split('<script>')[1].split('</script>')[0],context)
assert.equal($('lab').hidden,false)
assert.equal($('number').textContent,65)
assert.equal(study.trace.length,study.questions)
// Reconstruct every transferred forecast using the exact signed payload
// and only earlier replies on the topic that Base actually chose.
const [opcode,version,stride,a,b,c,d] = JSON.parse(read('lesson.json')).packet.tokens
assert.deepEqual([opcode,version,stride],[529,1,4])
const field = (x,y)=>((x-1)*1001+y-1)/1e6
const inherited = {contrast:field(a,b),persistence:field(c,d)}
assert.deepEqual(inherited,lineage.at(-1).incumbent)
const device = read("device.jsonl").trim().split("\n").map(line=>JSON.parse(line))
assert.equal(device.length,study.questions)
const seen = []
for (const t of study.trace) {
  const {choice,usable} = device[t.turn-1]
  assert.equal(choice.turn,t.turn)
  assert.equal(choice.question,t.base.question)
  assert.equal(choice.probability,t.base.probability)
  assert.equal(usable,t.base.bits>0)
  const role = t.base.question.split(' ').at(-1)
  const history = seen.map(s=>s.role===role?s.event:'skip')
  assert.equal(context.forecast(inherited,history),t.base.probability,'Forecast on turn '+t.turn)
  seen.push({role,event:t.base.bits>0?'yes':'no'})
  $('scrub').oninput({target:{value:t.turn}})
  assert.equal($('number').textContent,t.turn)
  for (const name of ['cold','base']) {
    assert.equal($(name+'Ask').textContent,t[name].question)
    assert.equal($(name+'Answer').textContent,t[name].answer || 'I don’t know.')
    assert($(name+'Score').textContent.endsWith(t[name].bits.toFixed(2)+' bits'))
  }
  assert(!/NaN|undefined/.test($('marks').innerHTML))
}
$('start').onclick()
assert($('prev').disabled)
$('next').onclick()
assert.equal($('number').textContent,2)
$('switch').onclick()
assert.equal($('number').textContent,65)
$('different').onclick()
assert.notEqual($('baseAsk').textContent,$('coldAsk').textContent)

// The same four-turn forecast test as base/model_test.go.
const candidate = {contrast:.75,persistence:.0625}
assert.equal(context.forecast(candidate,['yes']),.640625)
assert.equal(context.forecast(candidate,['yes','skip','skip','skip']),.517578)
assert.equal(context.forecast(candidate,['no','skip','skip','skip']),.482422)
for (const [i,g] of lineage.entries()) {
  $('generations').children[i].onclick()
  assert.equal($('pin').textContent,g.pin)
  assert.equal($('contrastValue').textContent,g.contrast.toFixed(6))
  $('yes').onclick()
  for (let turn=0;turn<3;turn++) $('skip').onclick()
  const p = Math.round((1+g.contrast**2*g.persistence)*500000)/1e6
  assert.equal($('forecast').textContent,(100*p).toFixed(1)+'%')
  $('reset').onclick()
  assert.equal($('forecast').textContent,'50.0%')
}
for (const [i,p] of study.panels.entries()) {
  $('panel').value=String(i)
  $('panel').onchange()
  for (const row of p.rows.filter(r=>r.id!=='base')) {
    $('compare').value=row.id
    $('compare').onchange()
    assert($('gain').textContent.includes(Math.abs(row.gain).toFixed(4)))
    assert.equal($('rows').children.length,p.rows.length)
  }
  for (const [j,point] of p.curve.entries()) {
    $('trend').children[j].onclick()
    assert($('checkpoint').textContent.includes(point.bits.toFixed(4)))
  }
}
const follow = JSON.parse(read("adaptation.json"))
assert.equal($('weights').children.length,follow.panels.length)
for (const [index,panel] of follow.panels.entries()) {
  const byID = id=>panel.rows.find(r=>r.id===id)
  const weight = (100*byID("adapt").final_prior_weight).toFixed(1)+"%"
  const line = $('weights').children[index].children
  assert.equal(line[1].firstElementChild.style.width,weight)
  assert.equal(line[2].textContent,weight)
  const cells = $('adaptScores').children[index].children
  assert.equal(cells[0].textContent,line[0].textContent)
  for (const [i,id] of ['base','adapt','adapt_fixed'].entries()) {
    assert.equal(cells[i+1].textContent,byID(id).bits.toFixed(4))
  }
  assert(byID('base').low>0)
  const fixed = byID('adapt_fixed')
  if (panel.name==='Unannounced') assert(fixed.high<0)
  else assert(fixed.low<=0 && fixed.high>=0)
}
console.log('Checked',study.trace.length,'turns,',lineage.length,'generations and',study.panels.length,'study panels and',follow.panels.length,'follow-up panels.')
