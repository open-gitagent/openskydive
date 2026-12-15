---
status: accepted
---
# Comm Head is reached over https, its own certificate pinned

Comm Head listens on the AVD's internal address, so anything on that
network could read what the Console sends it (its access token, and the
sealed values of every session) or call it. Comm Head therefore always
serves https with a certificate of its own: on its first start it makes
an ECDSA P-256 key and a self-signed certificate, kept beside its
settings and readable only by its account, and uses them from then on.
`commhead fingerprint` prints the certificate's fingerprint (lowercase
hex of the SHA-256 of its DER, 64 characters), and `commhead serve` logs
it as it starts. Comm Head does not start without an access token of at
least 32 characters.

The Console takes a computer's address as `https://` only, as Comm Head
serves nothing else, not even on the Console's own computer, and never a
link-local or cloud metadata address; it checks an address before it
connects to read its certificate. It pins the fingerprint: the one the person gives when adding
the computer or changing its address or certificate, or else the one the
computer presents then, answered so the person can compare it with what
`commhead fingerprint` printed. Every later call checks it and refuses
another. A new address or certificate also pauses the computer's
triggers until a person confirms it, so records are never sent to a
computer someone repointed. The pin is kept as `computers.cert_sha256`.

## Considered Options

- **Mutual TLS**: Comm Head would also check the Console's certificate.
  Stronger, but each AVD then needs the Console's certificate authority
  and a way to renew; the access token already proves the Console, once
  it cannot be read in transit.
- **A signature with a key made when the AVD is registered**: no TLS,
  but sealed values would still cross the network readable.
- **Certificates signed by an authority**: no pin to compare, but AVDs on
  internal addresses rarely have names an authority signs, and an
  internal authority is one more thing for each customer to run.
- **The AVD calling out to the Console** (outbound only, nothing
  listening on the AVD): safer on the AVD, but needs the AVD to reach the
  Console, which the target networks may not allow.

## Consequences

- Adding a computer means one more value to check: its fingerprint. A
  person who skips the comparison trusts whatever answered on first use.
- A Comm Head set up again makes a new certificate: the Console refuses
  it until a person gives the new fingerprint (`PUT /api/computers/{id}`
  with `cert_sha256`), which pauses its triggers until confirmed.
- A computer kept with an http address before this is not called until
  it is given its https address and fingerprint.
