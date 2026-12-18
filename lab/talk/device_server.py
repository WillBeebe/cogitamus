"""A microphone and speaker console for two separately running minds."""
import json
from http.server import HTTPServer

from device import ROOT, Circuit, decode, wave_pcm
from server import Handler


class DeviceConsole(HTTPServer):
    def __init__(self, args, circuit):
        super().__init__(('127.0.0.1', args.port), ConsoleHandler)
        self.circuit = circuit
        self.args = args

    def device(self, name):
        if name not in ('Mac', 'Elora'):
            raise ValueError('Choose Mac or Elora.')
        return self.circuit.a if name == 'Mac' else self.circuit.b


class ConsoleHandler(Handler):
    # Device exchange is serialized on the server thread. Only the owner of
    # this loopback console can initiate a turn; no port is exposed on Elora.
    def do_GET(self):
        if not self.allowed():
            return self.respond({},403)
        if self.path == '/':
            page=(ROOT/'device.html').read_text()
            if self.server.args.language:
                page=page.replace('Tell the Mac that your keys are in the blue bag. Tell Elora that the blue bag is in the car. Ask Elora where your keys are, with sharing enabled. The two minds exchange signed Fari facts, then you can stop the Mac mind and ask Elora again.',
                    'Tell the Mac “I think the brass compass is in the velvet pouch.” Tell Elora “The velvet pouch is in the garden shed.” Ask Elora where the brass compass is. Ask “Are you sure?” Then give a conflicting location and see how Elora asks you to clarify.')
            return self.respond(page.encode())
        if self.path == '/devices':
            a,b = self.server.circuit.a,self.server.circuit.b
            return self.respond({'open_names':self.server.args.language or self.server.args.events,
                                 'events':self.server.args.events,'initiative':self.server.args.initiative,'devices':[
                dict(name=d.name, host=d.info['host'], system=d.info['system'],
                     arch=d.info['arch'], online=d.process.poll() is None)
                for d in (a,b)]})
        return self.respond({},404)

    def do_POST(self):
        if not self.allowed() or self.headers.get('Origin') != 'http://' + self.headers.get('Host',''):
            return self.respond({},403)
        if self.path not in ('/turn','/forget','/stop','/restart'):
            return self.respond({},404)
        try:
            size = int(self.headers.get('Content-Length','0'))
            if not 0 < size <= 440000 or self.headers.get_content_type() != 'application/json':
                raise ValueError('Invalid recording.')
            payload = json.loads(self.rfile.read(size))
            if not isinstance(payload,dict):
                raise ValueError('Expected a device and recording.')
            if self.path == '/restart':
                self.server.circuit.stack.close()
                self.server.circuit = Circuit(self.server.args)
                return self.respond({'status':'Both minds have fresh memories and signing identities.'})
            device = self.server.device(payload['device'])
            if device.process.poll() is not None:
                raise ValueError('That mind has stopped. Restart the console for a fresh pair.')
            if self.path == '/forget':
                device.command('forget-peer')
                result = {'status':'Imported facts cleared.'}
                if self.server.args.initiative:
                    result['intentions'] = device.inspect('intentions')['intentions']
                return self.respond(result)
            if self.path == '/stop':
                device.close()
                return self.respond({'status':f'{device.name} mind stopped.'})
            if type(payload.get('share')) is not bool:
                raise ValueError('Choose whether to ask the other mind.')
            other = self.server.circuit.b if device is self.server.circuit.a else self.server.circuit.a
            share = payload['share'] and other.process.poll() is None
            if 'text' in payload:
                if not (self.server.args.language or self.server.args.events) or 'pcm' in payload:
                    raise ValueError('Send only one recording or text message.')
                row=self.server.circuit.text_turn(device.name,payload['text'],share=share)
            else:
                raw = decode(payload['pcm'])
                if len(raw) % 2 or not 3200 <= len(raw) <= 320000:
                    raise ValueError('Record one sentence under ten seconds.')
                review = self.server.args.events and payload.get('review', True) is not False
                row = self.server.circuit.turn(device.name, wave_pcm(raw), share=share, review=review)
            return self.respond(row)
        except (ValueError, KeyError, TypeError, json.JSONDecodeError) as error:
            return self.respond({'error':str(error)[:240]},400)
        except (RuntimeError, OSError) as error:
            return self.respond({'error':str(error)[:240]},503)


def serve(args):
    with Circuit(args) as circuit, DeviceConsole(args,circuit) as server:
        print(f'Two-device console on http://127.0.0.1:{server.server_port}/', flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
        finally:
            server.circuit.stack.close()
