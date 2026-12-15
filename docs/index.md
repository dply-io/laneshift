# Introduction

<ArtHero section />

laneshift lets an existing Laravel application serve **selected routes from Rust or Go** while PHP keeps
serving everything else, behind one domain. The lanes can share sessions, auth, CSRF, cache, locks and
queues with Laravel.

<RouteHero />

Type a path above to see which lane answers it. The first matching rule wins.

## Get started

Follow the [Quick start](/quick-start): install, add one rule per lane, run `php artisan laneshift:dev`, check that it works.

## Which page do I need?

| You want to | Read |
|---|---|
| Understand how it works and move your first route | [Move a route](/move-a-route) |
| Use the logged-in user in a lane | [Sessions, auth, CSRF](/features/sessions) |
| Compare a lane with PHP before switching | [Shadow requests](/features/shadow#shadow-requests) |
| Find out what is misconfigured | [Doctor and troubleshooting](/features/doctor) |
| Try things in the browser | [Playground](/playground) |
| Send a job, cache value or request between PHP, Rust and Go | [Send work](/send-work) |
| Roll a route out slowly | [Shadow, canary, fallback](/features/shadow) |
| See what is not supported | [Limits](/reference/limits) |

## Before you rely on it

- It is early: nothing is published to Packagist or crates.io. Test it yourself before production traffic.
- Laravel middleware does not run on lane routes. Auth, throttling, policies and logging have to be done in the lane.
- Read [Before you start](/quick-start#before-you-start): shared keys, and which session stores work.
