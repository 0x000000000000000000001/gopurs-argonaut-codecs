# gopurs-argonaut-codecs

[Argonaut](https://github.com/purescript-contrib/purescript-argonaut) JSON codecs (`EncodeJson`, `DecodeJson`, combinators, and standard instances) with native Go typed record decoding plans and streaming/text JSON fast paths for the `gopurs` compiler.

## Local Go development

This checkout is part of the `gopurs` library family. Use the
[local Go development guide](../gopurs/README.md#develop-one-library-locally)
for toolchain setup, sibling dependencies, Spago configuration and Go commands.

Run the test suite locally (Release and Dev):

```sh
./bin/test
./bin/test --dev
```

`./bin/test` runs `Test.Main`, the native Go record-plan and streaming tests
with `-race` (`test/record-plan.mjs`), and the end-to-end typed-plans and buffer
ownership suite (`test/typed-plans.mjs`).

## Installation

Install `argonaut-codecs` with [Spago](https://github.com/purescript/spago):

```sh
spago install argonaut-codecs
```

## Quick start

Use `encodeJson` to encode PureScript data types as `Json` and `decodeJson` to decode `Json` into PureScript types, with helpful error messages if decoding fails.

```purs
type User = { name :: String, age :: Maybe Int }

userToJson :: User -> Json
userToJson = encodeJson

userFromJson :: Json -> Either JsonDecodeError User
userFromJson = decodeJson
```

## Documentation

1. Module documentation is [published on Pursuit](https://pursuit.purescript.org/packages/purescript-argonaut-codecs).
2. Written documentation is kept in [the docs directory](./docs).
3. Usage examples can be found in [the test suite](./test).
