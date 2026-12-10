package io.github.nimsam.tandem.server

import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition

/** Exposes LocalServers to JavaScript as the `TandemServer` native module. */
class TandemServerModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("TandemServer")

    // Start as soon as the JavaScript runtime exists, before the first screen asks.
    OnCreate {
      appContext.reactContext?.let { LocalServers.start(it) }
    }

    Function("status") {
      LocalServers.status()
    }

    Function("restart") {
      appContext.reactContext?.let { LocalServers.restart(it) }
      Unit
    }
  }
}
