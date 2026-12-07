# Engineering Deploy Guide

## Rollback

If a deploy fails health checks, roll back with the previous image tag and page on-call.

## Pipelines

CI builds on every push to main. Do not force-push release tags.
