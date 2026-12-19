"""Audit a verifier using two paid replies per shift and no outcome feedback."""
import argparse
from contextlib import ExitStack
from fractions import Fraction
from http.server import HTTPServer
import json
import os
from pathlib import Path
import subprocess
import uuid

from device import Device, sha
import investigation as lab
from revision import command

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'verifier-evidence'
OBSERVATIONS = ROOT/'verifier-observations.json'
CHANNELS = ('board', 'primary', 'third')
POLICIES = ('audit', 'guarded')


def session(args, shifts, mode):
    # Inputs are isolated at process boundaries. The board sees only the eight
    # visible stations per shift. Each checker holds a single potential tape.
    with ExitStack() as stack:
        flag = '--verifier-atlas' if mode == 'audit' else '--verifier-guarded'
        atlas = stack.enter_context(Device('Atlas', [os.environ['TALK_MIND'], flag]))
        others, links = {}, {}
        for role in CHANNELS:
            if role == 'board':
                cmd = [os.environ['TALK_MIND'], '--verifier-board']
            else:
                cmd = command(args, 2, '--verifier-'+role)
            peer = others[role] = stack.enter_context(Device(role, cmd))
            call, pins = uuid.uuid4().hex, [atlas.public, peer.public]
            for end in (atlas, peer):
                end.command('join', role=role, call=call, peers=pins)
            links[role] = dict(circuit=dict(call=call, pins=pins), transfers=[])
        others['board'].command('load', batches=[s['batch'] for s in shifts])
        for key in ('primary', 'third'):
            others[key].command('load', answers=[s[key] for s in shifts])
        decisions = []
        for i in range(1, 65):
            send = atlas.command('start')
            # Enforce two slots across both reference streams before delivery.
            for slot in range(4):
                role = send['role']
                if slot in (1, 2):
                    assert role in ('primary', 'third')
                    assert send['frame']['tokens'][:3] == [493, i, slot]
                else:
                    assert role == 'board' and send['frame']['tokens'][:2] == [491 if not slot else 495, i]
                response = others[role].command('receive', packet=send['packet'])
                ack = atlas.command('receive', packet=response['packet'])
                lab.transfer(links[role], send, response, ack)
                if slot < 3:
                    send = ack['question']
                else:
                    assert 'question' not in ack
                    decisions.append(ack['verdict'])
        peers = dict(atlas=atlas.info, **{k: p.info for k, p in others.items()})
        return dict(peers=peers, links=links, decisions=decisions)


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    shifts = json.loads(raw)['shifts']
    assert len(shifts) == 64 and all(set(s) == {'batch', 'primary', 'third'} for s in shifts)
    sessions = {}
    for mode in POLICIES:
        sessions[mode] = session(args, shifts, mode)
        decisions = sessions[mode]['decisions']
        trigger = next((i for i, x in enumerate(decisions, 1) if x['after']['quarantined']), None)
        print(mode, 'first quarantine', trigger, 'paired shifts',
              [i for i, x in enumerate(decisions, 1) if x['paired']], flush=True)
    return dict(observations_sha256=sha(raw), sessions=sessions)


def verify_links(data):
    peers, links = data['peers'], data['links']
    assert set(peers) == {'atlas', *CHANNELS} and set(links) == set(CHANNELS)
    assert len({x['author'] for x in peers.values()}) == 4
    for role, link in links.items():
        assert link['circuit']['pins'] == [peers['atlas']['public'], peers[role]['public']]
        subprocess.run([os.environ['TALK_MIND'], '--verifier-'+role+'-audit'],
                       input=json.dumps(link), text=True, stdout=subprocess.PIPE, check=True)
        for tx in link['transfers']:
            q, a = tx['request'], tx['response']
            assert q['sender'] == peers['atlas']['author'] and q['kind'] == 'say'
            assert a['sender'] == peers[role]['author'] and a['kind'] == 'refer'
            assert a['reply_to'] == q['id']
    return {role: iter(link['transfers']) for role, link in links.items()}


def reconstruct(mode, shifts, data):
    """Recompute in exact fractions from purchased bits. Ignore every saved
    decision until its purchases, probabilities and settings are derived."""
    streams = verify_links(data)

    def exchange(role, request, response):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request and tx['response']['tokens'] == response

    streak = bouts = 0
    conflicts, archive = [], []
    quarantined = False
    assert len(data['decisions']) == len(shifts) == 64
    for i, s in enumerate(shifts, 1):
        board = s['batch']
        view = [x for b in board for x in (b['family']+1, b['load'], b['default']+1)]
        exchange('board', [491, i], [492, i, *view])
        paired = streak >= 5 and not quarantined
        if paired and not conflicts:
            bouts += 1
        keep = [c for c in archive if c['source'] == 'primary']
        if paired or quarantined:
            keep = keep[:-streak]
        keep += [c for c in archive if c['source'] == 'third']
        priors = []
        for b in board:
            group = [c for c in keep if c['family'] == b['family']]
            errors = sum(1 if c['source'] == 'primary' else 2 for c in group)
            dissent = sum(c['answer'] != c['default'] for c in group)
            p = Fraction(8+10*dissent-errors, 16+10*len(group)-2*errors)
            priors.append(max(Fraction(1, 20), min(Fraction(19, 20), p)))
        if paired:
            j = max(range(8), key=lambda k: (priors[k], board[k]['load']))
            orders = [dict(station=j, source=key) for key in ('primary', 'third')]
        else:
            top = sorted(range(8), key=lambda k: -board[k]['load'])[:2]
            orders = [dict(station=j, source='third' if quarantined else 'primary') for j in top]
        verdict = dict(streak=streak, conflicts=sum(conflicts[-3:]), quarantined=quarantined,
                       orders=orders, paired=paired, prior=list(map(float, priors)))
        paid, posterior = [], priors.copy()
        for slot, order in enumerate(orders, 1):
            j, key = order['station'], order['source']
            bit, original = s[key][j], board[j]['default']
            exchange(key, [493, i, slot, j+1], [494, i, slot, j+1, bit+1])
            paid.append(dict(order, answer=bit, default=original, family=board[j]['family']))
            if key == 'primary':
                if bit == original:
                    streak += 1
                    if paired:
                        continue
                else:
                    streak, conflicts = 0, []
            factor = 9 if key == 'primary' else 4
            odds = posterior[j]/(1-posterior[j])
            odds = odds*factor if bit != original else odds/factor
            posterior[j] = odds/(1+odds)
        archive.extend(paid)
        if paired and streak:
            conflicts.append(int(paid[1]['default'] != paid[1]['answer']))
            if mode == 'guarded':
                hits = sum(conflicts)
                lr = Fraction(75, 18)**hits * Fraction(25, 82)**(len(conflicts)-hits)
                quarantined = lr >= 20*bouts*(bouts+1)
            else:
                quarantined = sum(conflicts[-3:]) >= 2
        chosen = [p > Fraction(1, 2) for p in posterior]
        mask = 1+sum(1 << j for j, alt in enumerate(chosen) if alt)
        exchange('board', [495, i, mask], [496, i, mask])
        verdict.update(paid=paid, posterior=list(map(float, posterior)), alternate=chosen,
                       after=dict(streak=streak, conflicts=sum(conflicts[-3:]), quarantined=quarantined))
        actual = data['decisions'][i-1]
        assert set(actual) == set(verdict)
        for field, want in verdict.items():
            got = actual[field]
            if field in ('prior', 'posterior'):
                assert len(got) == 8 and all(abs(a-b) < 1e-12 for a, b in zip(got, want)), (mode, i, field)
            else:
                assert got == want, (mode, i, field, got, want)
    assert all(next(stream, None) is None for stream in streams.values())


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    assert set(data['sessions']) == set(POLICIES)
    for mode, item in data['sessions'].items():
        reconstruct(mode, json.loads(raw)['shifts'], item)
    print('Verified 1,024 signed frames on six streams and reconstructed 256 purchases across two runs.')


def bookmarks(data):
    # Retrospective explanations are recorded after both sessions end.
    events = [
        (34, 'Five matches', 'My usual verifier has agreed with the original five times in a row. I’ll use both of my next checks on the same station.'),
        (35, 'First conflict', 'At station six, my usual verifier matches the original. The third source disagrees. One disagreement could be noise. I’ll check again.'),
        (36, 'Second conflict', 'At station seven, the third source disagrees again. I’ll set the usual verifier aside. I still have only two checks per shift.'),
        (37, 'New route', 'I sent both checks to the third source, one for station four and one for station six. This source can make mistakes too.'),
    ]
    d = data['sessions']['audit']['decisions']
    assert d[33]['after']['streak'] == 5 and not d[33]['paired']
    for j in (34, 35):
        assert d[j]['paired'] and d[j]['orders'][0]['station'] == j-29
        assert d[j]['after']['conflicts'] == j-33 and d[j]['after']['quarantined'] == (j == 35)
    assert d[36]['orders'] == [dict(source='third', station=s) for s in (3, 5)]
    return [dict(shift=i, title=title, narration=words) for i, title, words in events]


def save(data, folder):
    from speech import Speech
    voice = Speech()
    folder.mkdir(parents=True, exist_ok=False)
    data['runs'] = bookmarks(data)
    for i, run in enumerate(data['runs'], 1):
        clip = voice.say(run['narration'], 'af_heart')
        (folder/f'{i}.wav').write_bytes(clip)
        run['audio_sha256'] = sha(clip)
    (folder/'trace.json').write_text(json.dumps(data, indent=2)+'\n')



def replay():
    trace = json.loads((PROOF/'trace.json').read_text())
    item = trace['sessions']['audit']
    frames = 2*sum(len(x['transfers']) for x in item['links'].values())
    return dict(results=json.loads((ROOT/'verifier-results.json').read_text()),
                holdout=json.loads((ROOT/'verifier-holdout.json').read_text()),
                runs=trace['runs'], frames=frames, streams=len(item['links']))


def check():
    trace = json.loads((PROOF/'trace.json').read_text())
    audit(trace)
    # The fresh processes run in a directory with no previous trace,
    # simulator, scorecard, audio or saved benchmarks.
    local = lab.blind_replay('verifier')
    audit(local)
    for mode, session_data in trace['sessions'].items():
        peers = session_data['peers']
        assert peers['atlas']['system'] == peers['board']['system'] == 'darwin'
        assert peers['primary']['system'] == peers['third']['system'] == 'linux'
        assert peers['primary']['pid'] != peers['third']['pid']
        assert peers['atlas']['pid'] != peers['board']['pid']
        assert session_data['decisions'] == local['sessions'][mode]['decisions']
    for i, mark in enumerate(bookmarks(trace), 1):
        mark['audio_sha256'] = sha((PROOF/f'{i}.wav').read_bytes())
        assert mark == trace['runs'][i-1]
    page = replay()
    assert (len(page['runs']), page['frames'], page['streams']) == (4, 512, 3)
    tape = json.loads(OBSERVATIONS.read_text())
    record = page['results']['replay']
    assert tape['seed'] == record['seed'] == 93001
    assert len(record['shifts']) == 64
    for i, row in enumerate(record['shifts']):
        assert row['shift'] == i+1 and row['batch'] == tape['shifts'][i]['batch']
        decision = trace['sessions']['audit']['decisions'][i]
        assert all(row['audit'][k] == v for k, v in decision.items())
    for key in ('results', 'holdout'):
        for scenario in page[key]['scenarios'].values():
            for phase in ('before', 'after'):
                block = scenario[phase]
                for s in block['scores'].values():
                    assert s['primary_checks']+s['third_checks'] == s['checks'] == 2*block['shifts']
    print('Blind replay, budgets, signed station settings and all four recordings match.')


class Replay(lab.Replay):
    page = ROOT/'verifier.html'
    payload = staticmethod(replay)

    def do_GET(self):
        if self.path == '/trace.json' and self.allowed():
            return self.respond(json.loads((PROOF/'trace.json').read_text()))
        return super().do_GET()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='mode', required=True)
    for key in ['check', 'text', 'blind']:
        commands.add_parser(key)
    commands.add_parser('audit').add_argument('trace', type=Path, nargs='?', default=PROOF/'trace.json')
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    commands.add_parser('serve').add_argument('--port', type=int, default=8191)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Verifying the verifier at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not PROOF.exists() and not list(ROOT.glob('*-results.json'))
        assert not list(ROOT.glob('*-holdout.json')) and not list(ROOT.glob('*-scorecard.json'))
        with (ROOT/'blind.json').open('x') as output:
            json.dump(collect(args), output)
    elif args.mode == 'check':
        check()
    elif args.mode == 'audit':
        audit(json.loads(args.trace.read_text()))
    else:
        result = collect(args)
        audit(result)
        if args.mode == 'demo':
            save(result, args.output)
