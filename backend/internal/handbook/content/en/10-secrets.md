# My secrets

When your assistant should use other services, such as the ticket system, the ordering
system or the laboratory information system (LIMS), it needs their access keys. Those do not belong in its configuration or in
the chat. Store them under **My secrets** instead.

![Secrets through TK](images/secrets.svg)

## Access to a web service

Per secret: a name (what the assistant calls it), what it is for, the value, how it is
inserted (for example as the header `Authorization: Bearer …`) and which addresses it
may go to. The value is stored encrypted and never shown again.

The assistant never sees the key. It names the secret and the request; TK inserts the
key and sends the request, only to the allowed addresses. *Example:* Frank has his
assistant order the two new GC columns in the ordering system; the access is stored in
TK as the secret "ordering".

## SSH keys

The same for machines: you store a private SSH key, the login name and the allowed
machines, for example the server of the chromatography software, from which the
assistant fetches the results of a measurement series. The assistant names machine and
command, TK signs in and runs it. On first
contact TK remembers the machine's fingerprint and later refuses a different one.

## Safety

- Every use is recorded in the audit log.
- It only works when the token allows it ("agent may use my secrets").
- A secret belongs to you alone; nobody sees its value, no admin either.
