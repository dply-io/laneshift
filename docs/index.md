# laneshift

laneshift moves single routes of your app to another language, behind one domain.

- **Your app** is the Laravel, Rails or AdonisJS application you have today.
- **A lane** is the other language a route moves to: a small server that answers that route.

A proxy sits in front. It sends each listed route to its lane and everything else to your app.

```
                    ┌─► lane      (the routes you list)
browser ─► proxy ───┤
                    └─► your app  (everything else)
```

Lanes can read your app's login, so a signed-in user stays signed in. Pick your app and lane at the top of any page: the docs then show only those.

**Next:** [Quick start](/quick-start). It takes about five minutes.

::: warning Early software
Nothing is published to a package registry yet. Test it yourself before production traffic. Your app's middleware does not run on lane routes: check the user, limits and permissions in the lane.
:::
