# Notes

## Step 1: Setup and tooling

### What I already know about databases
- Needs a primary key, based in table formats
- Very basic knowledge, have worked and had classes to this previously
- No deep understanding of how it works underneath, only know the surface level of how to query against it, writing, logging, reading, and etc. 
- Different database types I understand

### What I hope to learn
- Deep understanding of how a database is implemented
- Can benchmark these type of things and understand bottlenecks

## Step 2: In-memory store and API

### Pointers in Go: `&` and `*`

- `&` means "address of". It makes a pointer to something.
- `*` has two uses:
  - **In a type:** `*MemStore` means "a pointer to a `MemStore`".
  - **On a pointer value:** `*p` follows the pointer to the value (dereferencing).

```go
x := 5
p := &x          // p holds the address of x
fmt.Println(*p)  // 5
*p = 10          // x is now 10
```

### Why use a pointer receiver?

- **Without one**, Go copies the value on each method call. Changes to the copy wouldn't affect the original store.
- **With one**, every call works on the same store.
- Copying a struct that contains a `sync.RWMutex` would copy the lock, which is a bug. `go vet` warns about it.

### What's a mutex
- A mutex makes sure only one goroutine at a time runs a piece of code that touches shared data.

Why I need one?
- Go can run many gorouttines at the same time. MemStore holds a map, and Go maps aren't safe to read and write from multiple goroutines at once. If two goroutines write at the same time, Go can crash with error -> concurrent map writes. 
- -race will catch this bug

Basic Idea:
- Mutex works like a bathroom key:
- Lock() takes the key, if someone else has it, you wait
- Unlock() puts it back.

What is RWMutex?
RWMutex has two kinds of locks
- Read Lock, RLock() & RUnlock(), many readers can hold at once, as long as nobody is writing
- Write Lock, Lock(), Unlock(), one writer, with no readers or other writers

My plan is single writer, many readers.
