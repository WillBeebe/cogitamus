// Offline verification of the interactive replay and signed lesson contents.
// The Go audit separately verifies signatures and Memoria rooms.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'

const read = name=>readFileSync(new URL(name,import.meta.url),'utf8')
const page = read('index.html')
const study = JSON.parse(read('results.json'))
const lessons = JSON.parse(read('handoffs.json'))
const matched = JSON.parse(read('matched.json'))

class Element {
  textContent=''
  children=[]
  attrs={}
  style={}
  constructor(text='',value=''){this.textContent=text;this.value=value}
  set innerHTML(raw){assert(!/undefined|NaN|Infinity/.test(raw));this.children=[]}
  append(...els){this.children.push(...els)}
  replaceChildren(...els){this.children=els}
  setAttribute(k,v){this.attrs[k]=v}
  scrollIntoView(){}
}
const elements=new Map()
for (const [,id] of page.split('<script>')[0].matchAll(/\bid="([^"]+)"/g)) {
  assert(!elements.has(id),'Duplicate element '+id)
  elements.set(id,new Element())
}
function $(id) {assert(elements.has(id),'Missing '+id);return elements.get(id)}
const env=vm.createContext({
  document:{getElementById:$,createElement:()=>new Element()},
  location:{hash:'#task-1'},history:{replaceState(){}},window:{},Option:Element,
  fetch:async path=>({ok:true,json:async()=>JSON.parse(read(path))}),
  console:{error:e=>{throw e}}
})
await vm.runInContext(page.split('<script>')[1].split('</script>')[0],env)
assert.equal($('lab').hidden,false)
assert($('prev').disabled)

// Enumerate all 18 combinations independently of the learner's shortcut.
// No hidden device labels, potential replies or outcomes enter this check.
const close=(a,b,eps=1e-8)=>assert(Math.abs(a-b)<eps,a+' versus '+b)
const sum=xs=>xs.reduce((a,b)=>a+b,0)
const percent=x=>(x*100).toFixed(1)+'%'
function likelihood(prior,s,probe) {
  let on=0,reference=0,evidence=0
  const coef=[0,0,0],active=[0,0,0],favorite=[0,0,0]
  for (let f=0;f<3;f++) for(let channel=0;channel<3;channel++) for (const sign of [-1,1]) {
    const w=prior[f]*(channel===f ? .8 : .1)/2
    const a=.5+.4*sign
    const b=.5+.4*sign*(channel===probe?-1:1)
    const seen=w*(s.reference?a:1-a)
    reference+=seen
    active[channel]+=seen
    on+=seen*b
    const posterior=seen*(s.bit?b:1-b)
    evidence+=posterior
    favorite[f]+=posterior
    coef[channel]+=.4*sign*posterior
  }
  return {
    chance:on/reference,trust:active.map(x=>x/reference),
    after:favorite.map(x=>.95*x/evidence+.05/3),
    forecast:coef.map(x=>x/evidence)
  }
}
const channels=['Memory','Witness','Challenger']
for (const [g,t] of study.trace.entries()) {
  const probs=t.prior.map(p=>[...p])
  for (const [j,s] of t.steps.entries()) {
    $('map').children[g].children[j+1].onclick()
    assert($('predict').hidden && $('act').disabled)
    const p=probs[s.context]
    const probes=channels.map((_,i)=>likelihood(p,s,i))
    const value=probes.map(r=>Math.round(1e6*Math.min(r.chance,1-r.chance)))
    assert.equal(s.probe,value.indexOf(Math.max(...value)))
    const selected=probes[s.probe]
    close(s.probability,selected.chance)
    for (const i of [0,1,2]) {
      close(p[i],s.before[i])
      close(selected.after[i],s.after[i])
      close(selected.trust[i],s.trust[i])
      close(selected.forecast[i],s.forecast[i])
      $('channels').children[i].onclick()
      assert.equal($('observed').textContent,'?')
      assert.equal($('channels').children[i].attrs['aria-pressed'],'true')
    }
    probs[s.context]=selected.after
    $('act').onclick()
    assert.equal($('predict').hidden,false)
    assert.equal($('observed').textContent,s.bit?'On · 1':'Off · 0')
    assert($('stageTitle').textContent.includes(channels[s.probe]))
    $('copyProbe').onclick()
    const term=s.forecast.map((x,i)=>x*(i===s.probe?-1:1))
    assert.equal($('chance').textContent,percent(.5+sum(term)))
    $('resetDials').onclick()
    const input=$('dials').children[0].children[1]
    input.value='-0.3'
    input.oninput()
    assert.equal($('chance').textContent,percent(.5-.3*s.forecast[0]+s.forecast[1]+s.forecast[2]))
    $('alt').onclick()
    assert($('predict').hidden)
    $('alt').onclick()
    assert.equal($('predict').hidden,false)
  }
  const tokens=lessons[g].packet.tokens
  assert.equal(tokens.length,20)
  assert.deepEqual(tokens.slice(0,2),[531,1])
  for (const k of [0,1,2]) {
    $('contexts').children[k].onclick()
    $('strips').children[g].onclick()
    const values=$('matrix').children[k].children
    for (const i of [0,1,2]) {
      const a=2+6*k+2*i
      const x=((tokens[a]-1)*1001+tokens[a+1]-1)/1e6
      close(t.after[k][i],x)
      close(probs[k][i],x,.0000011)
      if (g+1<study.generations) close(study.trace[g+1].prior[k][i],x)
      assert.equal(values[1+i].textContent,percent(x))
    }
  }
}
assert($('next').disabled)
for (const [i,p] of study.panels.entries()) {
  $('panel').value=String(i)
  $('panel').onchange()
  assert.equal($('shock').hidden,p.id!=='reversal')
  const diagnostic=matched.panels.find(q=>q.id===p.id)
  for (const [j,key] of ['one','same','random'].entries()) {
    const cells=$('matchedRows').children[j].children
    for (const [k,field] of ['gain','low','high'].entries()) {
      assert(cells[k+1].textContent.includes(Math.abs(diagnostic[key][field]).toFixed(5)))
    }
  }
  for (const field of ['gain','low','high']) {
    assert($('misdirected').textContent.includes(Math.abs(diagnostic.misdirected[field]).toFixed(5)))
  }
  const policy=id=>p.rows.find(r=>r.id===id)
  if (p.id==='stable' || p.id==='replication') {
    for(const id of ['reset','uniform','pooled','shuffle','random']) assert(policy(id).low>0)
    assert(policy('practice').low<=0 && policy('practice').high>=0)
  }
  if(p.id==='null') assert(policy('uniform').low<=0 && policy('uniform').high>=0)
  for (const other of p.rows.filter(r=>r.id!=='atlas')) {
    $('compare').value=other.id
    $('compare').onchange()
    assert($('why').textContent)
    assert($('gain').textContent.includes(Math.abs(other.gain).toFixed(5)))
    for (let g=0;g<=study.generations;g++) {
      $('axis').children[g].onclick()
      const rows=$('readScores').children
      assert.equal(rows[0].children[2].textContent,p.zero.toFixed(5))
      assert.equal(rows[1].children[2].textContent,other.one[g].toFixed(5))
      assert.equal(rows[2].children[2].textContent,other.brier[g].toFixed(5))
      assert.equal($('scores').children[p.rows.indexOf(other)].children[2].textContent,percent(other.accuracy[g]))
    }
  }
}
const {runs}=JSON.parse(read('strategy.json'))
assert.equal($('follow').hidden,false)
for (const [k,run] of runs.entries()) {
  $('run').value=String(k)
  $('run').onchange()
  assert(run.rows.find(r=>r.id==='equal').low>0)
  if (k===1) {
    const own=run.rows.find(r=>r.id==='own_equal')
    assert(own.low<=0 && own.high>=0)
  }
  for (const group of run.groups) {
    $('group').value=group.id
    $('group').onchange()
    for (const [g,weights] of group.weights.entries()) {
      $('weightChart').children[g].onclick()
      close(sum(weights),1)
      for(const [j,v] of weights.entries()) {
        assert.equal($('weights').children[j].children[2].textContent,percent(v))
      }
    }
    for (const [j,p] of run.rows.entries()) {
      if (j!==0) {
        $('policy').value=p.id
        $('policy').onchange()
        assert($('policyGain').textContent.includes(Math.abs(p.gain).toFixed(5)))
      }
      const cells=$('policies').children[j].children
      assert.equal(cells[1].textContent,group.brier[j].toFixed(5))
      assert.equal(cells[2].textContent,p.brier.toFixed(5))
    }
  }
}
console.log('Reconstructed every choice, forecast and context update across 48 tasks. Matched eight lessons and checked all study panels, identical readings and both strategy runs.')
