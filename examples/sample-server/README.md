# sample-server

A server to try requests against; [sample-api](../sample-api) is its collection. Data is kept in memory and resets on restart.

```bash
go run .                 # http://127.0.0.1:8080
go run . -addr :9000     # listen on all interfaces
go test ./...
```

| Protocol  | Endpoint |
|-----------|----------|
| REST      | `GET/POST /users`, `GET/PUT/DELETE /users/{id}`, `/echo` |
| GraphQL   | `POST /graphql` (`users`, `user(id)`, `createUser`) |
| SOAP      | `POST /soap` (`GetUser`, SOAP 1.1 and 1.2, no WSDL) |
| WebSocket | `GET /ws` (echo) |
| SSE       | `GET /sse` (5 events, 1 per second) |
| Sample    | `/sample/...`: bearer login, users and an OAuth 2.0 provider (user `kevin`, password `hunter2`) |

Add `?delay=2s` or `?status=503` to any endpoint to simulate latency or errors.

## Examples

```bash
curl localhost:8080/users

curl localhost:8080/graphql -d '{"query":"{ users { id name } }"}'

curl localhost:8080/soap -H 'Content-Type: text/xml' -d '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><GetUser><id>1</id></GetUser></soap:Body></soap:Envelope>'

curl -N localhost:8080/sse
```
