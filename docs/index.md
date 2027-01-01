---
layout: home
hero:
  name: GoBuild.d
  text: Build Go across machines.
  tagline: Share cached packages, offload heavy compiles, trace builds and control parallelism.
  actions:
    - theme: brand
      text: Get started
      link: /en/getting-started
    - theme: alt
      text: Examples
      link: /en/examples/README
    - theme: alt
      text: 简体中文
      link: /zh-CN/
modules:
  - title: Remote cache
    illustration:
      src: /assets/remote-cache.svg
      alt: Three build nodes sharing a cache
    details: Check local disk first, then reuse packages built by other runners.
    link: /en/guides/remote-cache
  - title: Remote compilation
    illustration:
      src: /assets/remote-compilation.svg
      alt: A Gopher sends a package to a remote executor and gets the result back
    details: Move the heaviest packages to a larger host.
    link: /en/guides/remote-compilation
  - title: Build observability
    illustration:
      src: /assets/build-observability.svg
      alt: A Gopher magnifies one span in a build trace
    details: Connect slow compiler calls to cache misses and resource usage.
    link: /en/guides/build-observability
  - title: Build workflow
    illustration:
      src: /assets/build-workflow.svg
      alt: A Gopher conducts sequential and parallel compilation tasks
    details: Limit local memory peaks by serializing selected packages.
    link: /en/guides/build-workflow
---
