# sample-server

A server to try requests against; [sample-api](../sample-api) is its collection. Data is kept in memory and resets on restart.

```bash
go run .                 # http://127.0.0.1:8080
go run . -addr :9000     # listen on all interfaces
go test ./...
```

| Protocol  | Endpoint |
|-----------|----------|
| REST      | `GET/POST /users`, `GET/PUT/PATCH/DELETE /users/{id}`, `/echo`, `/pages?page=&limit=`, `/status/{code}`, `/redirect/{n}`, `/cookies`, `/cookies/set`, `POST /form`, `POST /upload`, `/html`, `/xml`, `/image`, `/gzip` |
| GraphQL   | `POST /graphql` (`users`, `user(id)`, `createUser`, `updateUser`, `deleteUser`) |
| SOAP      | `POST /soap` (`GetUser`, `ListUsers`, `CreateUser`; SOAP 1.1 and 1.2, no WSDL) |
| WebSocket | `/ws` (echo), `/ws/ticker?count=&interval=` (the server pushes, then closes) |
| SSE       | `/sse?count=&interval=&event=` (5 events, 1 per second by default) |
| Kafka     | `/kafka/...`, imitating the Confluent REST Proxy, see below |
| Sign-in   | `/auth/...`, one endpoint per method, see below |
| Sample    | `/sample/...`: bearer login, users and an OAuth 2.0 provider (user `kevin`, password `hunter2`) |

Add `?delay=2s` or `?status=503` to any endpoint to simulate latency or errors.

## Sign-in

Fixed demo credentials; nonces and timestamps are not checked for freshness.

| Method | Endpoint | Credentials |
|--------|----------|-------------|
| Basic, Digest, WSSE | `/auth/basic`, `/auth/digest`, `/auth/wsse` | `kevin` / `hunter2` |
| NTLM (v2) | `/auth/ntlm` | `kevin` / `hunter2`, domain `BRUGO` |
| Bearer | `/auth/bearer`, `/auth/graphql`, `/auth/sse` | token `brugo-token` |
| API key | `/auth/apikey` | `X-API-Key: brugo-key` or `?api_key=brugo-key` |
| Cookie session | `POST /auth/session/login` (form), `/auth/session/me`, `POST /auth/session/logout` | `kevin` / `hunter2` |
| Basic on a WebSocket | `/auth/ws` | `kevin` / `hunter2` |
| AWS Signature v4 | `/auth/awsv4` | key `AKIDEXAMPLE`, secret `wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY` |
| OAuth 1.0 (HMAC-SHA1/256) | `/auth/oauth1` | consumer `brugo-consumer` / `consumer-secret`, token `brugo-access` / `access-secret` |
| Akamai EdgeGrid | `/auth/edgegrid` | client token `brugo-client-token`, secret `brugo-client-secret`, access token `brugo-access-token` |
| OAuth 2.0 | `/sample/oauth/authorize`, `/sample/oauth/token` | clients `brugo-pkce` (PKCE), `brugo-web` / `web-secret`, `brugo-machine` / `machine-secret`, `brugo-implicit` |

## Kafka over HTTP

Not Kafka: one partition per topic, kept in memory, at most 1000 records. A consumer always continues from where its group left off.

| Call | What it does |
|------|--------------|
| `POST /kafka/topics/{topic}` `{"records":[{"key":…,"value":…}]}` | publish; creates the topic |
| `GET /kafka/topics`, `GET /kafka/topics/{topic}` | list topics, describe one |
| `POST /kafka/consumers/{group}` `{"name":"c1"}` | create a consumer |
| `POST …/instances/{name}/subscription` `{"topics":[…]}` | subscribe |
| `GET …/instances/{name}/records` | poll what is new |
| `DELETE …/instances/{name}` | leave |
| `GET /kafka/topics/{topic}/stream?wait=3s` | the records as server-sent events, waiting for more |

## Examples

```bash
curl localhost:8080/users

curl localhost:8080/graphql -d '{"query":"{ users { id name } }"}'

curl localhost:8080/soap -H 'Content-Type: text/xml' -d '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><GetUser><id>1</id></GetUser></soap:Body></soap:Envelope>'

curl -N localhost:8080/sse
```
