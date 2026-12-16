# Sign-in provider logos

`provider_icons.go` holds the logos shown on the sign-in button. They come from
[Simple Icons](https://simpleicons.org) v16.41.0, released under
[CC0 1.0](https://github.com/simple-icons/simple-icons/blob/develop/LICENSE.md).
Simple Icons does not carry Microsoft's logo; its four squares are drawn here.

The logos are trademarks of their owners. sparekey shows one only to name the
identity provider the button signs in with; this is not an endorsement.

To add one: take its path and hex from the `simple-icons` npm package
(`icons/<slug>.svg`, `data/simple-icons.json`), add an entry to
`providerIcons`, and add the name to the README's `SPAREKEY_OIDC_PROVIDER_ICON` row.
