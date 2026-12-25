# Numbers

[![Go Report Card](https://goreportcard.com/badge/github.com/icco/numbers)](https://goreportcard.com/report/github.com/icco/numbers)

Tiny HTTP service that returns a single character from `book.txt`, indexed by
the current position within the UTC week.

## API

| Method | Path       | Description                                                          |
|--------|------------|----------------------------------------------------------------------|
| `GET`  | `/`        | Plain-text decimal codepoint of the current character.               |
| `GET`  | `/json`    | JSON: `character`, `nanoseconds_passed`, `nanoseconds`, `length`, `lookup`. |
| `GET`  | `/healthz` | Liveness probe.                                                      |
| `GET`  | `/metrics` | OTel HTTP semconv metrics in Prometheus exposition format.           |

A character lasts about 1.34 seconds, so poll `/json` and print only when `lookup` changes:

```ruby
require 'json'
require 'open-uri'

$stdout.sync = true
last = nil
loop do
  data = JSON.parse(URI.open('https://numbersstation.blue/json').read)
  print data['character'].chr unless data['lookup'] == last
  last = data['lookup']
  sleep 0.5
end
```

## Running

```bash
go run .
```

```bash
docker build -t numbers .
docker run --rm -p 8080:8080 numbers
```
