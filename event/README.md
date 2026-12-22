# mast/event

What [mast](https://github.com/luminyra/mast) tells apps' backends of: the types, NATS subjects and JSON bodies of the events it posts to webhooks and publishes to NATS JetStream.

```sh
go get github.com/luminyra/mast/event@latest
```

The module depends on the standard library and dove's event envelope alone, so any service can decode mast's events without mast's gRPC contract. `TypeOf` tells what an event is, `Decode[event.ReleasePublishedData]` reads it, and their errors on a body that is not an event match `ErrMalformed`. The [SDK](../sdk) receives the events, by webhook or, with `dove.EventHandler(events.Handle, event.ErrMalformed)`, from NATS.
