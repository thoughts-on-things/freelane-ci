# Changelog

## [0.13.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.12.1...v0.13.0) (2026-12-29)


### Features

* add Zipline as a provider ([#67](https://github.com/thoughts-on-things/freelane-ci/issues/67)) ([815ef3f](https://github.com/thoughts-on-things/freelane-ci/commit/815ef3ff9ab84d0326979659ac4f91aa8932d49a))


### Build System

* **deps-dev:** bump vite from 8.3.1 to 8.4.4 ([#66](https://github.com/thoughts-on-things/freelane-ci/issues/66)) ([48bd291](https://github.com/thoughts-on-things/freelane-ci/commit/48bd291357b50e13324e856cc26e036b034d8146))

## [0.12.1](https://github.com/thoughts-on-things/freelane-ci/compare/v0.12.0...v0.12.1) (2026-12-12)


### Bug Fixes

* recheck runner placement and registration before dispatch ([#63](https://github.com/thoughts-on-things/freelane-ci/issues/63)) ([5e86079](https://github.com/thoughts-on-things/freelane-ci/commit/5e86079aae5fd4364e2849e0e68769764627dcaf))

## [0.12.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.11.0...v0.12.0) (2026-12-12)


### Features

* **web:** redesign the control plane around an interactive runner rack ([#61](https://github.com/thoughts-on-things/freelane-ci/issues/61)) ([7ff66cc](https://github.com/thoughts-on-things/freelane-ci/commit/7ff66cc13419748938f9c0860d3b11b25592a564))

## [0.11.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.10.0...v0.11.0) (2026-12-11)


### Features

* revamp the dashboard around flow, machines and fixes ([#57](https://github.com/thoughts-on-things/freelane-ci/issues/57)) ([dba1765](https://github.com/thoughts-on-things/freelane-ci/commit/dba1765eed02fefd5c99abfa8776ddc67a1656cd))
* route jobs by OS version, including macOS 27 ([#59](https://github.com/thoughts-on-things/freelane-ci/issues/59)) ([42958c0](https://github.com/thoughts-on-things/freelane-ci/commit/42958c08f215521d048644dd46d8c87203d66f59))

## [0.10.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.9.0...v0.10.0) (2026-12-11)


### ⚠ BREAKING CHANGES

* harden the dashboard and API for a public address ([#55](https://github.com/thoughts-on-things/freelane-ci/issues/55))

### Features

* harden the dashboard and API for a public address ([#55](https://github.com/thoughts-on-things/freelane-ci/issues/55)) ([a4f1d37](https://github.com/thoughts-on-things/freelane-ci/commit/a4f1d3716f7fa8ab1596c64cb9f089a12a47cb8c))

## [0.9.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.8.0...v0.9.0) (2026-12-11)


### ⚠ BREAKING CHANGES

* rebuild self-hosted pools as a control plane, node agents and a web service ([#53](https://github.com/thoughts-on-things/freelane-ci/issues/53))

### Features

* add freelaned autoscaler with a Docker backend ([#48](https://github.com/thoughts-on-things/freelane-ci/issues/48)) ([78b879f](https://github.com/thoughts-on-things/freelane-ci/commit/78b879fd57b9db0c22ad68657d75ca16a87f8a67))
* add live dashboard and fleet API to freelaned ([#51](https://github.com/thoughts-on-things/freelane-ci/issues/51)) ([9b0bb93](https://github.com/thoughts-on-things/freelane-ci/commit/9b0bb93d2010c4ffba2081a756f35976eaaa57f9))
* publish runner, broker and daemon images for arm64 ([#52](https://github.com/thoughts-on-things/freelane-ci/issues/52)) ([0f59052](https://github.com/thoughts-on-things/freelane-ci/commit/0f5905212e9ef5a1a60224d97ed687816b927b36))
* rebuild self-hosted pools as a control plane, node agents and a web service ([#53](https://github.com/thoughts-on-things/freelane-ci/issues/53)) ([2e8a155](https://github.com/thoughts-on-things/freelane-ci/commit/2e8a15583fab719ef345fed1ff723e0610837fcb))
* serve actions/cache from freelaned ([#50](https://github.com/thoughts-on-things/freelane-ci/issues/50)) ([da4e366](https://github.com/thoughts-on-things/freelane-ci/commit/da4e3665881b99fe757512ff724182242ad0e521))

## [0.8.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.7.0...v0.8.0) (2026-12-07)


### Features

* add require_runner_state for self-hosted providers ([#42](https://github.com/thoughts-on-things/freelane-ci/issues/42)) ([be83430](https://github.com/thoughts-on-things/freelane-ci/commit/be834308dd5537d239ca6925b3cd80672f4f3574))


### Documentation

* add agent instructions and tech stack ADR ([#44](https://github.com/thoughts-on-things/freelane-ci/issues/44)) ([ed2eba9](https://github.com/thoughts-on-things/freelane-ci/commit/ed2eba9a7762ddb0812866f03d8f2a64a4095f58))
* add contributor guide and self-hoster rules ([#46](https://github.com/thoughts-on-things/freelane-ci/issues/46)) ([13cf1b1](https://github.com/thoughts-on-things/freelane-ci/commit/13cf1b1ba28914bc25cf55c3987b3f2c3c325579))

## [0.7.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.6.0...v0.7.0) (2026-12-07)


### Features

* **runner:** mint JIT configs in the runner when no broker is reachable ([#40](https://github.com/thoughts-on-things/freelane-ci/issues/40)) ([b62bb8d](https://github.com/thoughts-on-things/freelane-ci/commit/b62bb8d71e57768d6759985274c5677bc7bacdae))

## [0.6.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.5.0...v0.6.0) (2026-12-07)


### ⚠ BREAKING CHANGES

* **deps:** update to latest toolchain and provider pricing ([#25](https://github.com/thoughts-on-things/freelane-ci/issues/25))

### Features

* add ephemeral runner image and JIT broker for self-hosted pools ([#36](https://github.com/thoughts-on-things/freelane-ci/issues/36)) ([869b742](https://github.com/thoughts-on-things/freelane-ci/commit/869b742bc7c9d675db987d3d6f5e7748ae0260ae))
* route to self-hosted runners while they have capacity ([#35](https://github.com/thoughts-on-things/freelane-ci/issues/35)) ([dede469](https://github.com/thoughts-on-things/freelane-ci/commit/dede4692eed7b0d66827c1058bc5946b4cc529cc))


### Build System

* **deps:** bump node from 24-alpine to 25-alpine in /docker ([#37](https://github.com/thoughts-on-things/freelane-ci/issues/37)) ([3da520f](https://github.com/thoughts-on-things/freelane-ci/commit/3da520f8974377816f04fce11135381ffd80ddc0))
* **deps:** update to latest toolchain and provider pricing ([#25](https://github.com/thoughts-on-things/freelane-ci/issues/25)) ([5513b7d](https://github.com/thoughts-on-things/freelane-ci/commit/5513b7d5fb6f9c49a00291dacbdf974f6d3eff74))

## [0.5.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.4.0...v0.5.0) (2026-07-13)


### Features

* **action:** learn usage and batch workflow routing ([#15](https://github.com/thoughts-on-things/freelane-ci/issues/15)) ([0a97567](https://github.com/thoughts-on-things/freelane-ci/commit/0a9756706c9c012ff053ccc9aad7b83c4fc39b33))

## [0.4.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.3.0...v0.4.0) (2026-07-11)


### Features

* **cli:** add provider-aware workflow onboarding ([#14](https://github.com/thoughts-on-things/freelane-ci/issues/14)) ([4d32185](https://github.com/thoughts-on-things/freelane-ci/commit/4d32185fdf939c9082180ac846fca66b74487eb1))
* **cli:** migrate github actions workflows ([dcccb32](https://github.com/thoughts-on-things/freelane-ci/commit/dcccb3284e440d02b4b10e1b8ced5cd896bf0fbc))


### Bug Fixes

* **cli:** handle multi-label workflow runners ([#13](https://github.com/thoughts-on-things/freelane-ci/issues/13)) ([1b1badb](https://github.com/thoughts-on-things/freelane-ci/commit/1b1badb34b14ef4d38beeb0ad6542d9907bd683d))


### Documentation

* remove internal planning artifacts ([d472a95](https://github.com/thoughts-on-things/freelane-ci/commit/d472a952fbb0bdf9210f916fbc26826a02402f58))

## [0.3.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.2.1...v0.3.0) (2026-07-09)


### Features

* **cli:** generate github actions workflow ([da36523](https://github.com/thoughts-on-things/freelane-ci/commit/da365231a80d038d7bd3791fa2cdc4a3d317c629))

## [0.2.1](https://github.com/thoughts-on-things/freelane-ci/compare/v0.2.0...v0.2.1) (2026-07-09)


### Bug Fixes

* **action:** run action on node 24 ([e244bec](https://github.com/thoughts-on-things/freelane-ci/commit/e244becf38d4ae65bbdc2be254f16e1eac4cca49))


### Documentation

* clarify npm trusted publisher setup ([4a3516e](https://github.com/thoughts-on-things/freelane-ci/commit/4a3516ef8a189baeb982a059a853efb575ad655e))

## [0.2.0](https://github.com/thoughts-on-things/freelane-ci/compare/v0.1.0...v0.2.0) (2026-07-09)


### Features

* **action:** add plain label output ([483b2e2](https://github.com/thoughts-on-things/freelane-ci/commit/483b2e29eb8476d56ca4ca51f8ec2627e10c487f))
* **action:** validate config before resolving ([adb376f](https://github.com/thoughts-on-things/freelane-ci/commit/adb376ff30454c229cd565e502a4af66366495fe))
* **cli:** add config init command ([fb56ca8](https://github.com/thoughts-on-things/freelane-ci/commit/fb56ca872159f6f818044f982be2b615d0f44ef4))
* **cli:** add plan command ([3f6041d](https://github.com/thoughts-on-things/freelane-ci/commit/3f6041d30e7ddde2321c3afb31b1d8daaa5a4c82))
* **cli:** add provider doctor command ([53421f1](https://github.com/thoughts-on-things/freelane-ci/commit/53421f137ded591d6516c74128d548d4895b946d))
* **cli:** add providers list command ([d6075aa](https://github.com/thoughts-on-things/freelane-ci/commit/d6075aa5c4685b0ea1fdbbf1e8c52113ef329860))
* **cli:** add usage report command ([65b46fc](https://github.com/thoughts-on-things/freelane-ci/commit/65b46fc8294e266eff1ac648a5ad51c2f81cd81b))
* **config:** add freelane schema ([d44c4aa](https://github.com/thoughts-on-things/freelane-ci/commit/d44c4aa1c36e2ab1173461370824a23d67319ecc))
* **config:** add validate command ([e73e7c0](https://github.com/thoughts-on-things/freelane-ci/commit/e73e7c0499f77fbf78a64bad780b828325a10e93))
* **config:** validate provider references ([a56c032](https://github.com/thoughts-on-things/freelane-ci/commit/a56c032897405667205accf5254a9adb2fd23ade))
* scaffold freelane ci router ([d17a91e](https://github.com/thoughts-on-things/freelane-ci/commit/d17a91e8ee5bfa5f2c483777d99bb49856f6a7ee))
* **usage:** apply synced minutes to routing ([c50e410](https://github.com/thoughts-on-things/freelane-ci/commit/c50e41002a6cef0dbb9ccb06f9e34965568140c7))
* **usage:** sync github workflow history ([d9afaf3](https://github.com/thoughts-on-things/freelane-ci/commit/d9afaf33a203734857567b521ea52fe20a7c98fc))


### Bug Fixes

* **action:** bundle runtime dependencies ([a6d6876](https://github.com/thoughts-on-things/freelane-ci/commit/a6d6876ced2a1c19e7c19674cf86b0f17991c2b6))
* **init:** use remote schema url ([afa4cbd](https://github.com/thoughts-on-things/freelane-ci/commit/afa4cbd108401fc96500ae47f5cdaa9c51706f91))
* **providers:** correct namespace macos labels ([4b93792](https://github.com/thoughts-on-things/freelane-ci/commit/4b93792598646b2262ee304d432ac179afa52cc2))


### Documentation

* add usage sync workflow example ([5a634a6](https://github.com/thoughts-on-things/freelane-ci/commit/5a634a659053c19db691472eb545eceb2d28fb08))


### Build System

* **deps-dev:** bump vitest from 3.2.7 to 4.1.10 ([41e6358](https://github.com/thoughts-on-things/freelane-ci/commit/41e6358cebf1fe0b2dd4bbb026dfb43113a34f5f))
* **deps-dev:** bump vitest from 3.2.7 to 4.1.10 ([029123b](https://github.com/thoughts-on-things/freelane-ci/commit/029123b95e29870266128365180e593a84f2df49))
* **deps:** bump the github-actions group with 2 updates ([#8](https://github.com/thoughts-on-things/freelane-ci/issues/8)) ([b4b204b](https://github.com/thoughts-on-things/freelane-ci/commit/b4b204bd6b0fb8683edfd9973ef1419628e7d6bc))
* **deps:** bump the npm-dependencies group with 3 updates ([#9](https://github.com/thoughts-on-things/freelane-ci/issues/9)) ([402196f](https://github.com/thoughts-on-things/freelane-ci/commit/402196f09c8c3d69014dec856f0b5d4eea87128e))

## Changelog

## Unreleased

- Bundle GitHub Action runtime dependencies.
- Dogfood Freelane `@main` in CI.
- Add release-please npm publishing workflow.
- Document CLI installation paths.
- Add plain runner label output for simple GitHub workflows.
- Dogfood the local GitHub Action in CI.
- Add GitHub Actions usage sync workflow example.
- Add tag-based release workflow.
- Verify provider label docs and correct Namespace macOS labels.
- Apply synced GitHub minute usage during routing.
- Add GitHub Actions usage sync from workflow job history.
- Add usage report CLI command for configured quota state.
- Use a remote schema URL in starter configs.
- Validate config by default in the GitHub Action.
- Add plan CLI command for multi-job quota simulation.
- Add providers list CLI command.
- Check provider references during config validation.
- Add config validate CLI command.
- Add init CLI command for starter configs.
- Add provider doctor CLI command.
- Add JSON Schema for Freelane config.
- Scaffold GitHub Action and CLI router.
- Add provider research and MVP architecture.
