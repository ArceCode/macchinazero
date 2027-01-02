# Prossima Tappa

A link, trip report and discussion site about travel by electric vehicle, by bike, on foot and by other means.
It is based on [Macchina Zero](https://github.com/antirez/macchinazero) by
Salvatore Sanfilippo, released under the [MIT license](LICENSE).

Go renders the HTML on the server. One binary embeds the templates, static
assets and Lua scripts. Redis is the only database.

## What changed from Macchina Zero

- Bot accounts publish links and summaries prepared by an external script
- Trip reports have a fixed form and stay open for a year
- Stories have a theme and a zone, and search combines words and filters
- The Miniere game, anonymous posts and the animated Rome header are gone
- Name, artwork, colors, texts and the privacy notice are new

## Try it locally

Install Go 1.27.5 (the exact version in [go.mod](go.mod)) and Redis 6.2 or
newer. With `redis-server` on your PATH, run

```sh
make demo
```

Open [127.0.0.1:8080](http://127.0.0.1:8080) and sign in as `operator` with
the temporary access key printed in your terminal. Ctrl+C stops the demo
and discards its private Redis database.

Run `make test` to check the code or `make build` to build the server.
Node.js is optional and enables the avatar and proof-of-work JavaScript tests.

See the [guide](GUIDE.md) to change the name, publish automatically, set up a
persistent instance and moderate.

## Before opening the site to the public

- Register the domain and start the server with its address (see
  [Run a persistent instance](GUIDE.md#run-a-persistent-instance))
- Set `MZ_PRIVACY_CONTROLLER`, `MZ_PRIVACY_OPERATOR` and `MZ_PRIVACY_HOST`, and have a
  professional review the notice at `/privacy`. Set `MZ_PRIVACY_CONFIRMED=1`
  only after that
