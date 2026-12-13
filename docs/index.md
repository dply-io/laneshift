# Introduction

laneshift lets an existing Laravel application serve **selected routes from Rust or Go** while PHP keeps
serving everything else, behind one domain. The lanes can share sessions, auth, CSRF, cache, locks and
queues with Laravel.

<RouteHero />

Type a path above to see which lane answers it. The first matching rule wins.

## Get started

Follow the [Quick start](/quick-start): install, add one rule per lane, run `php artisan laneshift:dev`, check that it works.

## Before you rely on it

- It is early: nothing is published to Packagist or crates.io. Test it yourself before production traffic.
- Laravel middleware does not run on lane routes. Auth, throttling, policies and logging have to be done in the lane.
- Read [Before you start](/quick-start#before-you-start): shared keys, and which session stores work.

## Where to go next

| You want to | Read |
|---|---|
| Understand how it works | [Concepts](/concepts) |
| Move your first route | [Migration guide](/migration) |
| Use the logged-in user in a lane | [Sessions, auth, CSRF](/features/sessions) |
| Compare a lane with PHP before switching | [Shadow requests](/features/shadow) |
| Find out what is misconfigured | [Doctor](/features/doctor) and [Troubleshooting](/troubleshooting) |
| Try things in the browser | [Playground](/playground) |
