# Administration

This chapter is for admins and supervisors.

## Accounts and groups

Under **Admin** you create accounts (login, role, groups, first password), change
roles and delete accounts. Groups bundle people and are attached to departments.

## Settings

- **Approval**: new documents of user1 and user2 wait for approval.
- **Language** of the installation for new accounts.
- **Curator**: how often the collection is checked.
- **Notifications** by webhook or e-mail: backup failed, services unreachable,
  documents waiting too long for approval, a weekly overview.

## Dashboard

Activity, search statistics, storage, backup state and response times per tool at a
glance.

## Curator

The curator checks the collection regularly and reports: documents without department
or links, expired ones, drafts left lying, documents that are too large or badly cut,
possible duplicates and questions that are searched often but answered badly. An
assistant can work through this list.

## Audit log

Who did what to which document, department or account and when, with a change view
and the origin (browser, or assistant with the token's name).

## Backups

TK backs itself up daily, checks every backup and keeps them for 7 days, 4 weeks and
6 months. An encrypted copy can go off-site (S3 or SFTP).
