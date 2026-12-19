// Offline checks of the actual replay data and its interactive controls.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'

const read = name=>readFileSync(new URL(name,import.meta.url),'utf8')
const page = read('index.html')
const study = JSON.parse(read('results.json'))
const diagnostic = JSON.parse(read('diagnostic.json'))
const lessons = JSON.parse(read('handoffs.json'))

// Minimal event targets for the inline script. Track dynamically created
// grid entries and SVG pointers too, so missing labels fail this test.
const elements = new Map()
class Element {
  value = ''
  textContent = ''
  children = []
  attrs = {}
  style = {}
  constructor(text='',value='') { this.textContent=text; this.value=value }
  set id(key) { elements.set(key,this) }
  set innerHTML(raw) {
    assert(!/undefined|NaN|Infinity/.test(raw))
    this.children=[]
    register(raw)
  }
  append(...children) { this.children.push(...children) }
  replaceChildren(...children) { this.children=children }
  setAttribute(name,value) { this.attrs[name]=value }
  scrollIntoView() {}
}
function register(html) {
  for (const [,id] of html.matchAll(/\bid="([a-zA-Z0-9]+)"/g)) {
    assert(!elements.has(id),'Duplicate '+id)
    elements.set(id,new Element())
  }
}
register(page.split('<script>')[0])
function $(id) { assert(elements.has(id),'Missing '+id);return elements.get(id) }
let tick
const context = vm.createContext({
  document:{getElementById:$,createElement:()=>new Element()},
  history:{replaceState(){}}, location:{hash:'#g1-test-1'}, window:{}, Option:Element,
  fetch:async path=>{assert(['results.json','diagnostic.json'].includes(path));return {ok:true,json:async()=>path==='results.json'?study:diagnostic}},
  console:{error:e=>{throw e}},
  setInterval:f=>{tick=f;return 1},clearInterval:()=>{tick=null}
})
await vm.runInContext(page.split('<script>')[1].split('</script>')[0],context)
assert.equal($('lab').hidden,false)
assert($('prev').disabled)
$('play').onclick()
tick()
assert.equal($('position').textContent,'Test 2 / 12')
$('play').onclick()
assert.equal(tick,null)
$('replay').onkeydown({key:'ArrowLeft',preventDefault(){}})
assert($('prev').disabled)

// Reconstruct every posterior and the nine candidate scores for each
// step using only past observations, with the supplied likelihood.
const sum = xs=>xs.reduce((a,b)=>a+b,0)
const entropy = p=>-p*Math.log2(p)-(1-p)*Math.log2(1-p)
const close = (a,b,eps=1e-8)=>assert(Math.abs(a-b)<eps,a+' versus '+b)
function probs(cell,d) {
  const a=d*Math.PI/24
  const z=(Math.floor(cell/3)-1)*Math.cos(a)+(cell%3-1)*Math.sin(a)
  return [-1,1].flatMap(sign=>[-.45,0,.45].map(move=>.05+.90/(1+Math.exp(-5*(sign*z+move)))))
}
function candidate(cell,weights) {
  const products = weights.map((w,d)=>probs(cell,d).map((p,i)=>p*w[i]))
  const p = sum(products.flat())
  const cost = sum(products.map((r,d)=>{
    const mass=sum(weights[d])
    return mass?mass*entropy(sum(r)/mass):0
  }))
  return {p,score:Math.max(0,entropy(p)-cost)}
}
for (const [g,t] of study.trace.entries()) {
  $('generations').children[g].onclick()
  assert.equal($('pin').textContent,t.pin)
  assert.equal($('pin').href,'memoria/'+t.room+'/'+t.pin+'.json')
  JSON.parse(read($('pin').href))
  const prior = g===0? Array(24).fill(1/24):study.trace[g-1].after
  t.prior.forEach((v,i)=>close(v,prior[i]))
  let weights=prior.map(p=>Array(6).fill(p/6))
  const visits=Array(9).fill(0)
  let fresh=Array.from({length:24},()=>Array(6).fill(1/144))
  for (const [k,s] of t.steps.entries()) {
    $('sequence').children[k].onclick()
    assert.equal($('position').textContent,'Test '+(k+1)+' / 12')
    const cell=s.x*3+s.y
    visits[cell]++
    // Recompute the counterfactual action before exposing the observed bit.
    const options=Array.from({length:9},(_,id)=>{
      const {p,score}=candidate(id,fresh)
      const joint=entropy(p)-sum(fresh.map((row,d)=>sum(probs(id,d).map((v,i)=>entropy(v)*row[i]))))
      return {id,a:Math.round(score*1e6),b:Math.round(joint*1e6)}
    })
    const alt=options.sort((x,y)=>y.a-x.a || y.b-x.b || x.id-y.id)[0].id
    assert.equal(alt,diagnostic.replay_without_prior[g][k])
    assert.equal($('cell'+alt).attrs['data-fresh'],'true')
    fresh=fresh.map((w,d)=>probs(cell,d).map((p,i)=>w[i]*(s.bit?p:1-p)))
    const norm=sum(fresh.flat())
    fresh=fresh.map(w=>w.map(v=>v/norm))
    assert.equal($('reading').textContent,s.bit?'On · 1':'Off · 0')
    assert.equal($('cell'+cell).attrs['aria-pressed'],'true')
    close(Math.max(...s.scores),s.information,.0000011)
    for (let i=0;i<9;i++) {
      const {p,score}=candidate(i,weights)
      close(score,s.scores[i])
      if (cell===i) close(p,s.probability)
      const el=$('cell'+i)
      assert.equal(el.children[0].textContent,s.scores[i].toFixed(3))
      assert.equal(el.children[1].children.length,visits[i])
      el.onclick()
      assert.equal(el.attrs['aria-current'],'true')
      assert($('selected').children[0].textContent.includes(s.scores[i].toFixed(5)))
    }
    weights=weights.map((w,d)=>probs(cell,d).map((p,i)=>w[i]*(s.bit?p:1-p)))
    const normalizer=sum(weights.flat())
    weights=weights.map(w=>w.map(v=>v/normalizer))
    weights.forEach((w,d)=>{
      close(sum(w),s.posterior[d])
      const cells=$('distribution').children[d].children
      assert.equal(cells[2].textContent,(100*s.posterior[d]).toFixed(2)+'%')
      assert.equal(cells[3].textContent,(100*t.after[d]).toFixed(2)+'%')
    })
  }
  const tokens=lessons[g].packet.tokens
  assert.deepEqual(tokens.slice(0,2),[530,1])
  assert.equal(tokens.length,50)
  t.after.forEach((p,d)=>{
    const units=(tokens[2*d+2]-1)*1001+tokens[2*d+3]-1
    close(p,units/1e6)
    close(p,sum(weights[d]),.0000011)
  })
}
assert($('next').disabled)
for (const [i,p] of study.panels.entries()) {
  if (p.id==='shared' || p.id==='replication') {
    const row=id=>p.rows.find(r=>r.id===id)
    assert(row('reset').low>0 && row('balanced').low>0)
    assert(row('blind').low<=0 && row('blind').high>=0)
  }
  if (p.id==='unrelated') assert(p.rows.find(r=>r.id==='reset').high<0)
  $('panel').value=String(i)
  $('panel').onchange()
  const d=diagnostic.panels[i]
  assert.equal(d.id,p.id)
  assert.equal(d.changed[0],0)
  assert.equal(d.changed.length,study.generations)
  assert(d.changed.every(x=>x>=0&&x<=study.budget*study.worlds))
  const final=id=>p.rows.find(r=>r.id===id).brier.at(-1)
  close(d.reset_minus_blank.gain,final('reset')-final('blind'))
  assert($('changed').textContent.includes(sum(d.changed).toLocaleString('en-US')))
  for (const r of p.rows.filter(r=>r.id!=='atlas')) {
    $('compare').value=r.id
    $('compare').onchange()
    assert($('large').textContent.includes(Math.abs(r.gain).toFixed(5)))
    assert($('compareNote').textContent)
    for (let g=0;g<=study.generations;g++) {
      $('axis').children[g].onclick()
      const tr=$('scores').children[p.rows.indexOf(r)]
      assert.equal(tr.children[1].textContent,r.brier[g].toFixed(5))
      assert.equal(tr.children[2].textContent,(r.accuracy[g]*100).toFixed(2)+'%')
    }
  }
}
console.log('Reconstructed 96 readings, 864 candidate scores and eight lessons. Exercised every study, comparison and checkpoint.')
