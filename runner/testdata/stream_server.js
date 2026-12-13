// A WebSocket echo server and a gRPC server with reflection, for the tests. Modules come from
// the installed @usebruno/cli, so nothing has to be added.
//
//   node stream_server.js <@usebruno/cli dir>   -> {"ws":port,"grpc":port}; exits with stdin
'use strict';

const path = require('path');
const { createRequire } = require('module');

const cli = createRequire(path.join(process.argv[2], 'src', 'index.js'));
const requests = createRequire(cli.resolve('@usebruno/requests'));
const { WebSocketServer } = requests('ws');
const grpc = requests('@grpc/grpc-js');
const loader = requests('@grpc/proto-loader');

const load = (file) => loader.loadSync(path.join(__dirname, file), { keepCase: true, longs: String, defaults: true, oneofs: true });
const greet = load('greet.proto');
const reflection = load('reflection.proto');

// ---- WebSocket ----

const wss = new WebSocketServer({
  port: 0,
  host: '127.0.0.1',
  verifyClient: ({ req }, done) => done(!req.url.startsWith('/reject'), 401, 'no entry')
});
wss.on('connection', (socket, req) => {
  socket.send(JSON.stringify({ hello: req.url, auth: req.headers.authorization || '', custom: req.headers['x-custom'] || '' }));
  socket.on('message', (data, binary) => {
    const text = data.toString();
    if (text === 'bye') return socket.close(4001, 'see you');
    if (text === 'binary') return socket.send(Buffer.from([0, 1, 2, 255]));
    if (text === 'big') return socket.send('{"id": 9007199254740993}');
    socket.send(data, { binary });
  });
});

// ---- gRPC ----

const reply = (call, message, big) => ({ message, auth: String(call.metadata.get('authorization')[0] || ''), big: big || '0' });

const greeter = {
  SayHello(call, done) {
    const { name, big } = call.request;
    const header = new grpc.Metadata();
    header.set('x-served-by', 'test');
    call.sendMetadata(header);
    const trailer = new grpc.Metadata();
    trailer.set('x-trailer', 'bye');
    if (name === 'fail') return done({ code: grpc.status.NOT_FOUND, details: 'nobody of that name', metadata: trailer });
    if (name === 'slow') return; // only a cancel ends it
    done(null, reply(call, `Hello ${name}`, big), trailer);
  },
  LotsOfReplies(call) {
    for (let i = 1; i <= (call.request.times || 3); i++) call.write(reply(call, `Hello ${call.request.name} #${i}`));
    call.end();
  },
  LotsOfGreetings(call, done) {
    const names = [];
    call.on('data', (m) => names.push(m.name));
    call.on('end', () => done(null, reply(call, `Hello ${names.join(', ')}`)));
  },
  Chat(call) {
    call.on('data', (m) => call.write(reply(call, `Hello ${m.name}`)));
    call.on('end', () => call.end());
  }
};

const reflectionInfo = (call) => {
  call.on('data', (req) => {
    const answer = { valid_host: req.host, original_request: req };
    if (req.message_request === 'list_services') {
      answer.list_services_response = { service: [{ name: 'greet.v1.Greeter' }, { name: 'grpc.reflection.v1alpha.ServerReflection' }] };
    } else {
      answer.file_descriptor_response = { file_descriptor_proto: greet['greet.v1.HelloRequest'].fileDescriptorProtos };
    }
    call.write(answer);
  });
  call.on('end', () => call.end());
};

const server = new grpc.Server();
server.addService(greet['greet.v1.Greeter'], greeter);
server.addService(reflection['grpc.reflection.v1alpha.ServerReflection'], { ServerReflectionInfo: reflectionInfo });
server.bindAsync('127.0.0.1:0', grpc.ServerCredentials.createInsecure(), (err, port) => {
  if (err) throw err;
  const done = () => process.stdout.write(JSON.stringify({ ws: wss.address().port, grpc: port }) + '\n');
  wss.address() ? done() : wss.on('listening', done);
});

process.stdin.on('end', () => process.exit(0)).resume();
