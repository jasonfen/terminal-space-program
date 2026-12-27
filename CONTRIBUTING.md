# Contributing

Fixes and features are welcome. If you changed the game, please send the change
back as a [pull request](https://github.com/jasonfen/terminal-space-program/pulls).
For something large, open an [issue](https://github.com/jasonfen/terminal-space-program/issues)
first.

## License

The game is licensed [AGPL-3.0](LICENSE). By opening a pull request you agree that
your change is yours to give, and that it is licensed the same way.

If you give others a changed version, or let them play on a server that runs one,
the license asks you to offer them its source. Sending it back here is a request,
not a condition.

## Before you open a pull request

```bash
go vet ./...
go test ./...
```

Add a test with each change, and say in the pull request what a player will notice.
