# Integration permissions

What each integration asks for, and the feature that needs it. Rezible asks for nothing else.

## Slack agent app

| Scope | Used for |
| --- | --- |
| `app_mentions:read` | Mentioning the app starts a conversation with the agent, or continues one in its thread. A mention reading `record action SIT-12: ...` or `record fix SIT-12: ...` records that action on the situation instead. |
| `channels:history` | Follow-up messages in a thread the agent was mentioned in, and the earlier messages of that thread it reads to decide whether to reply. Slack sends Rezible the messages of public channels the app is in; Rezible ignores all but replies in those threads. |
| `channels:read` | Choosing the channel for situation notices, and showing its name. |
| `chat:write` | Situation notices, the agent's replies, review request direct messages, and replies only the sender sees. |
| `chat:write.public` | Posting notices in a public channel the app has not joined. |
| `commands` | The agent's message shortcuts: annotating a message, "Record action", which records the message it is used on as an action of a situation, and "Report situation", which opens a situation from a person's report quoting the message it is used on. |
| `usergroups:read` | Syncing teams from Slack user groups. |
| `users:read` | Syncing members, and showing names in threads. |
| `users:read.email` | Matching Slack members to Rezible users by email. |

Event subscriptions: `app_mention`, `message.channels` and `app_home_opened`. The Home tab needs no scope.

## Slack incidents app

| Scope | Used for |
| --- | --- |
| `bookmarks:read`, `bookmarks:write` | Adding the incident's link as a bookmark in its channel, once. |
| `channels:manage` | Creating the incident channel. |
| `channels:read` | Finding an existing channel when the incident channel's name is taken, reading the channel topic, and listing its members. |
| `channels:write.invites` | Inviting the declarer and responders to the incident channel. |
| `channels:write.topic` | Setting the incident channel's topic. |
| `chat:write` | The incident announcement, the details message, milestone updates, and confirmations only the sender sees. |
| `chat:write.public` | Posting the announcement in a channel the app has not joined. |
| `commands` | The `/incident` command and the incident message shortcut. |
| `incoming-webhook` | The channel picked during install becomes the default announcement channel. |
| `pins:write` | Pinning the details message in the incident channel. |

Event subscriptions: none.

## GitHub App

The GitHub App's permissions are set in GitHub, not in this repository. It needs:

| Permission | Used for |
| --- | --- |
| Metadata: read | Listing the organization's repositories. GitHub requires it for every app. |
| Contents: read | Receiving `push` events, which record what changed in each repository, and comparing commits to link deployments to the pull requests they shipped. |
| Pull requests: read | Receiving `pull_request` events, and reading each pull request and the files it changes, which record pull requests and their revisions. |
| Organization members: read | Confirming that the user connecting an organization is an active admin of it. Only organizations the user administers are offered. |

Webhook events: `push` and `pull_request`. GitHub also sends every app its `installation` events; uninstalling or
suspending the app deletes the Rezible installation of that organization. Signing in to choose an installation uses
the user's own token, limited to the app's permissions.
