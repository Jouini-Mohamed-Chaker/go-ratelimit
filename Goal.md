# go-ratelimit

A **tiny, dependency-free rate limiter** for HTTP APIs in Go.  
Provides middleware for `net/http` and a standalone limiter you can use in any context (WebSocket, gRPC, etc.).

---

## ✨ Features

- **Token bucket** rate limiting (configurable burst + refill rate).
- **Simple middleware** for `net/http`.
- **In-memory only**, no external storage.
- **Customizable responses** when requests are blocked.
- Works with **any handler** (HTTP, WS, custom logic).
- **Thread-safe**, lightweight, <200 LOC.

---

## 📦 Installation

```bash
go get github.com/yourusername/go-ratelimit
````

---

## 🚀 Usage

### HTTP Middleware

```go
package main

import (
    "fmt"
    "net/http"
    "time"

    "github.com/yourusername/go-ratelimit"
)

func main() {
    limiter := ratelimit.New(10, time.Minute) // 10 requests per minute

    mux := http.NewServeMux()
    mux.Handle("/", limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        fmt.Fprintln(w, "Hello, world!")
    })))

    http.ListenAndServe(":8080", mux)
}
```

### Custom Response on Limit Exceeded

```go
limiter := ratelimit.New(5, time.Second*30)
limiter.OnLimitReached = func(w http.ResponseWriter, r *http.Request) {
    w.WriteHeader(http.StatusTooManyRequests)
    w.Write([]byte("Calm down, you are sending too many requests!"))
}
```

### Standalone Limiter (non-HTTP)

```go
limiter := ratelimit.New(3, time.Second*10)

for i := 0; i < 5; i++ {
    if limiter.Allow() {
        fmt.Println("Request allowed", i)
    } else {
        fmt.Println("Request blocked", i)
    }
}
```

---

## ⚙️ API Reference

### `func New(limit int, window time.Duration) *Limiter`

Creates a new limiter.

* **limit** → maximum number of requests.
* **window** → time duration for limit reset.

### `func (l *Limiter) Allow() bool`

Checks if a request is allowed. Returns `true` if allowed, `false` if blocked.

### `func (l *Limiter) Wrap(next http.Handler) http.Handler`

Middleware for `net/http`. Automatically calls `Allow()` before passing to `next`.

### `Limiter.OnLimitReached`

Optional hook:

```go
OnLimitReached func(w http.ResponseWriter, r *http.Request)
```

Called when a request is blocked. If not set, defaults to sending `429 Too Many Requests`.

---

## 🔮 Roadmap (Future Ideas)

* Add support for **per-IP rate limiting**.
* Add support for **global shared limiter** (all clients together).
* Add metrics counters (`Allowed`, `Blocked`).
* Add a `WithContext(ctx)` API for graceful shutdown.
