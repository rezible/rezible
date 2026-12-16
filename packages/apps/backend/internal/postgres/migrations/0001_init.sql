-- +goose Up
-- destructive: River baseline replaces its migration bookkeeping and removes unused internal tables.
-- create "agent_access_tokens" table
CREATE TABLE "agent_access_tokens" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "name" character varying NOT NULL, "token_hash" character varying NOT NULL, "expires_at" timestamptz NOT NULL, "revoked_at" timestamptz NULL, "last_used_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "agentaccesstoken_tenant_id" to table: "agent_access_tokens"
CREATE INDEX "agentaccesstoken_tenant_id" ON "agent_access_tokens" ("tenant_id");
-- create index "agentaccesstoken_token_hash" to table: "agent_access_tokens"
CREATE UNIQUE INDEX "agentaccesstoken_token_hash" ON "agent_access_tokens" ("token_hash");
-- create index "agentaccesstoken_tenant_id_user_id" to table: "agent_access_tokens"
CREATE INDEX "agentaccesstoken_tenant_id_user_id" ON "agent_access_tokens" ("tenant_id", "user_id");
-- create "agent_artifacts" table
CREATE TABLE "agent_artifacts" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "name" character varying NOT NULL, "parts" jsonb NOT NULL, "metadata" jsonb NOT NULL, "tenant_id" bigint NOT NULL, "agent_session_id" uuid NOT NULL, "last_agent_turn_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "agentartifact_tenant_id" to table: "agent_artifacts"
CREATE INDEX "agentartifact_tenant_id" ON "agent_artifacts" ("tenant_id");
-- create index "agentartifact_tenant_id_agent_session_id_name" to table: "agent_artifacts"
CREATE UNIQUE INDEX "agentartifact_tenant_id_agent_session_id_name" ON "agent_artifacts" ("tenant_id", "agent_session_id", "name");
-- create index "agentartifact_tenant_id_agent_session_id_created_at" to table: "agent_artifacts"
CREATE INDEX "agentartifact_tenant_id_agent_session_id_created_at" ON "agent_artifacts" ("tenant_id", "agent_session_id", "created_at");
-- create index "agentartifact_tenant_id_last_agent_turn_id" to table: "agent_artifacts"
CREATE INDEX "agentartifact_tenant_id_last_agent_turn_id" ON "agent_artifacts" ("tenant_id", "last_agent_turn_id");
-- create "agent_messages" table
CREATE TABLE "agent_messages" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "sequence" bigint NOT NULL, "role" character varying NOT NULL, "content" jsonb NOT NULL, "metadata" jsonb NOT NULL, "visible" boolean NOT NULL DEFAULT true, "tenant_id" bigint NOT NULL, "agent_session_id" uuid NOT NULL, "agent_turn_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "agentmessage_tenant_id" to table: "agent_messages"
CREATE INDEX "agentmessage_tenant_id" ON "agent_messages" ("tenant_id");
-- create index "agentmessage_tenant_id_agent_session_id_sequence" to table: "agent_messages"
CREATE UNIQUE INDEX "agentmessage_tenant_id_agent_session_id_sequence" ON "agent_messages" ("tenant_id", "agent_session_id", "sequence");
-- create index "agentmessage_tenant_id_agent_session_id_created_at" to table: "agent_messages"
CREATE INDEX "agentmessage_tenant_id_agent_session_id_created_at" ON "agent_messages" ("tenant_id", "agent_session_id", "created_at");
-- create index "agentmessage_tenant_id_agent_turn_id_sequence" to table: "agent_messages"
CREATE INDEX "agentmessage_tenant_id_agent_turn_id_sequence" ON "agent_messages" ("tenant_id", "agent_turn_id", "sequence");
-- create "agent_sessions" table
CREATE TABLE "agent_sessions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "agent_name" character varying NOT NULL, "scopes" jsonb NOT NULL, "input" bytea NULL, "metadata" jsonb NULL, "transcript_pruned_at" timestamptz NULL, "deleted_at" timestamptz NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "agentsession_tenant_id" to table: "agent_sessions"
CREATE INDEX "agentsession_tenant_id" ON "agent_sessions" ("tenant_id");
-- create index "agentsession_tenant_id_agent_name_created_at" to table: "agent_sessions"
CREATE INDEX "agentsession_tenant_id_agent_name_created_at" ON "agent_sessions" ("tenant_id", "agent_name", "created_at");
-- create "agent_session_bindings" table
CREATE TABLE "agent_session_bindings" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "provider_namespace" character varying NOT NULL, "provider_resource_ref" character varying NOT NULL, "closed_at" timestamptz NULL, "metadata" jsonb NULL, "agent_session_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NULL, "agent_turn_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "agentsessionbinding_tenant_id" to table: "agent_session_bindings"
CREATE INDEX "agentsessionbinding_tenant_id" ON "agent_session_bindings" ("tenant_id");
-- create index "agentsessionbinding_tenant_id_agent_session_id" to table: "agent_session_bindings"
CREATE INDEX "agentsessionbinding_tenant_id_agent_session_id" ON "agent_session_bindings" ("tenant_id", "agent_session_id");
-- create index "agentsessionbinding_tenant_id__b7df457d899c87ec57565071d8963d03" to table: "agent_session_bindings"
CREATE UNIQUE INDEX "agentsessionbinding_tenant_id__b7df457d899c87ec57565071d8963d03" ON "agent_session_bindings" ("tenant_id", "provider", "provider_namespace", "provider_resource_ref");
-- create "agent_turns" table
CREATE TABLE "agent_turns" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "sequence" bigint NOT NULL, "river_job_id" bigint NOT NULL, "input_tool_resume" jsonb NULL, "status" character varying NOT NULL, "attempt_id" uuid NULL, "attempt_renewed_at" timestamptz NULL, "started_at" timestamptz NULL, "finished_at" timestamptz NULL, "finish_reason" character varying NOT NULL DEFAULT '', "error" character varying NULL, "model" character varying NOT NULL DEFAULT '', "input_tokens" bigint NOT NULL DEFAULT 0, "cached_input_tokens" bigint NOT NULL DEFAULT 0, "output_tokens" bigint NOT NULL DEFAULT 0, "model_calls" bigint NOT NULL DEFAULT 0, "peak_input_tokens" bigint NOT NULL DEFAULT 0, "offered_tools" jsonb NULL, "agent_session_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "input_message_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "agentturn_tenant_id" to table: "agent_turns"
CREATE INDEX "agentturn_tenant_id" ON "agent_turns" ("tenant_id");
-- create index "agentturn_tenant_id_agent_session_id_sequence" to table: "agent_turns"
CREATE UNIQUE INDEX "agentturn_tenant_id_agent_session_id_sequence" ON "agent_turns" ("tenant_id", "agent_session_id", "sequence");
-- create index "agent_turn_one_active_per_session" to table: "agent_turns"
CREATE UNIQUE INDEX "agent_turn_one_active_per_session" ON "agent_turns" ("tenant_id", "agent_session_id") WHERE ((status)::text = ANY (ARRAY[('queued'::character varying)::text, ('running'::character varying)::text]));
-- create index "agent_turn_input_message_unique" to table: "agent_turns"
CREATE UNIQUE INDEX "agent_turn_input_message_unique" ON "agent_turns" ("tenant_id", "input_message_id") WHERE input_message_id IS NOT NULL;
-- create index "agentturn_tenant_id_agent_session_id_created_at" to table: "agent_turns"
CREATE INDEX "agentturn_tenant_id_agent_session_id_created_at" ON "agent_turns" ("tenant_id", "agent_session_id", "created_at");
-- create "alert_definitions" table
CREATE TABLE "alert_definitions" ("id" uuid NOT NULL, "title" character varying NOT NULL, "description" character varying NULL, "definition" character varying NULL, "expression" character varying NULL, "expression_origin" character varying NULL, "resolution_timeout_seconds" bigint NOT NULL, "identity_group_labels" jsonb NULL, "metadata_observed_at" timestamptz NOT NULL, "metadata_event_ref" character varying NOT NULL, "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "alertdefinition_tenant_id" to table: "alert_definitions"
CREATE INDEX "alertdefinition_tenant_id" ON "alert_definitions" ("tenant_id");
-- create index "alertdefinition_tenant_id_knowledge_entity_id" to table: "alert_definitions"
CREATE UNIQUE INDEX "alertdefinition_tenant_id_knowledge_entity_id" ON "alert_definitions" ("tenant_id", "knowledge_entity_id");
-- create "alert_episodes" table
CREATE TABLE "alert_episodes" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "started_at" timestamptz NOT NULL, "closed_at" timestamptz NULL, "highest_severity" character varying NOT NULL DEFAULT 'unknown', "identity_group_labels" jsonb NULL, "alert_definition_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NOT NULL, "environment_segment_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "alertepisode_tenant_id" to table: "alert_episodes"
CREATE INDEX "alertepisode_tenant_id" ON "alert_episodes" ("tenant_id");
-- create index "alertepisode_tenant_id_alert_definition_id_scope_started_at" to table: "alert_episodes"
CREATE INDEX "alertepisode_tenant_id_alert_definition_id_scope_started_at" ON "alert_episodes" ("tenant_id", "alert_definition_id", "environment_id", "environment_segment_id", "started_at");
-- create "alert_feedbacks" table
CREATE TABLE "alert_feedbacks" ("id" uuid NOT NULL, "actionable" boolean NOT NULL, "accurate" character varying NOT NULL, "documentation_available" boolean NOT NULL, "documentation_needs_update" boolean NOT NULL, "tenant_id" bigint NOT NULL, "alert_instance_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "alertfeedback_tenant_id" to table: "alert_feedbacks"
CREATE INDEX "alertfeedback_tenant_id" ON "alert_feedbacks" ("tenant_id");
-- create "alert_instances" table
CREATE TABLE "alert_instances" ("id" uuid NOT NULL, "instance_key" character varying NOT NULL, "grouping_key" character varying NOT NULL, "labels" jsonb NULL, "summary" character varying NULL, "severity" character varying NOT NULL DEFAULT 'unknown', "fired_at" timestamptz NOT NULL, "last_observed_at" timestamptz NOT NULL, "resolved_at" timestamptz NULL, "ended_at" timestamptz NULL, "end_reason" character varying NULL, "alert_episode_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "alertinstance_tenant_id" to table: "alert_instances"
CREATE INDEX "alertinstance_tenant_id" ON "alert_instances" ("tenant_id");
-- create index "alertinstance_tenant_id_alert_episode_id_instance_key_fired_at" to table: "alert_instances"
CREATE UNIQUE INDEX "alertinstance_tenant_id_alert_episode_id_instance_key_fired_at" ON "alert_instances" ("tenant_id", "alert_episode_id", "instance_key", "fired_at");
-- create "alert_instance_events" table
CREATE TABLE "alert_instance_events" ("id" uuid NOT NULL, "alert_instance_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "event_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "alertinstanceevent_tenant_id" to table: "alert_instance_events"
CREATE INDEX "alertinstanceevent_tenant_id" ON "alert_instance_events" ("tenant_id");
-- create index "alertinstanceevent_tenant_id_event_id" to table: "alert_instance_events"
CREATE UNIQUE INDEX "alertinstanceevent_tenant_id_event_id" ON "alert_instance_events" ("tenant_id", "event_id");
-- create "auto_watch_definitions" table
CREATE TABLE "auto_watch_definitions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "title" character varying NOT NULL, "reasoning" text NULL, "mode" character varying NOT NULL DEFAULT 'shadow', "check_json" jsonb NOT NULL, "check_revision" bigint NOT NULL DEFAULT 0, "verification" jsonb NULL, "verified_at" timestamptz NULL, "disabled_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "auto_watch_definition_scoped" CHECK (num_nonnulls(environment_id, knowledge_entity_id) >= 1));
-- create index "autowatchdefinition_tenant_id" to table: "auto_watch_definitions"
CREATE INDEX "autowatchdefinition_tenant_id" ON "auto_watch_definitions" ("tenant_id");
-- create index "autowatchdefinition_tenant_id_environment_id" to table: "auto_watch_definitions"
CREATE INDEX "autowatchdefinition_tenant_id_environment_id" ON "auto_watch_definitions" ("tenant_id", "environment_id");
-- create index "autowatchdefinition_tenant_id_knowledge_entity_id" to table: "auto_watch_definitions"
CREATE INDEX "autowatchdefinition_tenant_id_knowledge_entity_id" ON "auto_watch_definitions" ("tenant_id", "knowledge_entity_id");
-- create "change_links" table
CREATE TABLE "change_links" ("id" uuid NOT NULL, "match_method" character varying NOT NULL, "tenant_id" bigint NOT NULL, "change_point_id" uuid NOT NULL, "change_proposal_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "changelink_tenant_id" to table: "change_links"
CREATE INDEX "changelink_tenant_id" ON "change_links" ("tenant_id");
-- create index "changelink_change_point_id_change_proposal_id" to table: "change_links"
CREATE UNIQUE INDEX "changelink_change_point_id_change_proposal_id" ON "change_links" ("change_point_id", "change_proposal_id");
-- create "change_points" table
CREATE TABLE "change_points" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "provider_namespace" character varying NOT NULL, "provider_resource_ref" character varying NOT NULL, "kind" character varying NOT NULL, "occurred_at" timestamptz NOT NULL, "first_observed_at" timestamptz NOT NULL, "effective_at" timestamptz NULL, "external_url" character varying NULL, "tenant_id" bigint NOT NULL, "latest_event_id" uuid NOT NULL, "environment_id" uuid NOT NULL, "environment_segment_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "changepoint_tenant_id" to table: "change_points"
CREATE INDEX "changepoint_tenant_id" ON "change_points" ("tenant_id");
-- create index "changepoint_tenant_id_kind_pro_5e623ce7d993d4a423a1d7d6d8e297aa" to table: "change_points"
CREATE UNIQUE INDEX "changepoint_tenant_id_kind_pro_5e623ce7d993d4a423a1d7d6d8e297aa" ON "change_points" ("tenant_id", "kind", "provider", "provider_namespace", "provider_resource_ref");
-- create index "changepoint_tenant_id_kind_occurred_at" to table: "change_points"
CREATE INDEX "changepoint_tenant_id_kind_occurred_at" ON "change_points" ("tenant_id", "kind", "occurred_at");
-- create "change_point_involvements" table
CREATE TABLE "change_point_involvements" ("id" uuid NOT NULL, "role" character varying NOT NULL, "tenant_id" bigint NOT NULL, "change_point_id" uuid NOT NULL, "subject_alias_id" uuid NOT NULL, "evidence_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "changepointinvolvement_tenant_id" to table: "change_point_involvements"
CREATE INDEX "changepointinvolvement_tenant_id" ON "change_point_involvements" ("tenant_id");
-- create index "changepointinvolvement_change_point_id_subject_alias_id_role" to table: "change_point_involvements"
CREATE UNIQUE INDEX "changepointinvolvement_change_point_id_subject_alias_id_role" ON "change_point_involvements" ("change_point_id", "subject_alias_id", "role");
-- create index "changepointinvolvement_tenant_id_subject_alias_id_role" to table: "change_point_involvements"
CREATE INDEX "changepointinvolvement_tenant_id_subject_alias_id_role" ON "change_point_involvements" ("tenant_id", "subject_alias_id", "role");
-- create "change_proposals" table
CREATE TABLE "change_proposals" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "provider_namespace" character varying NOT NULL, "provider_resource_ref" character varying NOT NULL, "kind" character varying NOT NULL, "occurred_at" timestamptz NOT NULL, "state" character varying NOT NULL, "is_draft" boolean NOT NULL DEFAULT false, "number" bigint NULL, "title" character varying NOT NULL, "author" character varying NULL, "base_ref" character varying NOT NULL, "base_sha" character varying NOT NULL, "head_ref" character varying NOT NULL, "head_sha" character varying NOT NULL, "into_default_branch" boolean NOT NULL DEFAULT false, "merge_commit_sha" character varying NULL, "merged_at" timestamptz NULL, "external_url" character varying NULL, "tenant_id" bigint NOT NULL, "latest_event_id" uuid NOT NULL, "repo_entity_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "change_proposal_merged_has_merge" CHECK ((state = 'merged') = (merged_at IS NOT NULL AND merge_commit_sha IS NOT NULL)));
-- create index "changeproposal_tenant_id" to table: "change_proposals"
CREATE INDEX "changeproposal_tenant_id" ON "change_proposals" ("tenant_id");
-- create index "changeproposal_tenant_id_kind__a97149f50c666d5f0e160506c6cf9582" to table: "change_proposals"
CREATE UNIQUE INDEX "changeproposal_tenant_id_kind__a97149f50c666d5f0e160506c6cf9582" ON "change_proposals" ("tenant_id", "kind", "provider", "provider_namespace", "provider_resource_ref");
-- create index "changeproposal_tenant_id_repo_entity_id_merge_commit_sha" to table: "change_proposals"
CREATE INDEX "changeproposal_tenant_id_repo_entity_id_merge_commit_sha" ON "change_proposals" ("tenant_id", "repo_entity_id", "merge_commit_sha");
-- create index "changeproposal_tenant_id_repo_entity_id_merged_at" to table: "change_proposals"
CREATE INDEX "changeproposal_tenant_id_repo_entity_id_merged_at" ON "change_proposals" ("tenant_id", "repo_entity_id", "merged_at");
-- create "change_proposal_revisions" table
CREATE TABLE "change_proposal_revisions" ("id" uuid NOT NULL, "base_sha" character varying NOT NULL, "head_sha" character varying NOT NULL, "changed_files_summary" jsonb NOT NULL, "recorded_at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "change_proposal_id" uuid NOT NULL, "repository_evidence_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "changeproposalrevision_tenant_id" to table: "change_proposal_revisions"
CREATE INDEX "changeproposalrevision_tenant_id" ON "change_proposal_revisions" ("tenant_id");
-- create index "changeproposalrevision_change_proposal_id_base_sha_head_sha" to table: "change_proposal_revisions"
CREATE UNIQUE INDEX "changeproposalrevision_change_proposal_id_base_sha_head_sha" ON "change_proposal_revisions" ("change_proposal_id", "base_sha", "head_sha");
-- create "deployment_change_details" table
CREATE TABLE "deployment_change_details" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "started_at" timestamptz NULL, "started_at_from_receipt" boolean NOT NULL DEFAULT false, "finished_at" timestamptz NULL, "rollout_status" character varying NOT NULL, "revision_sha" character varying NULL, "version_label" character varying NULL, "linkage_coverage" character varying NULL, "compared_rollback_key" character varying NULL, "change_point_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "repo_entity_id" uuid NULL, "reverts_change_point_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "deployment_change_details_finished_when_terminal" CHECK ((rollout_status = 'started') = (finished_at IS NULL)));
-- create index "deployment_change_details_change_point_id_key" to table: "deployment_change_details"
CREATE UNIQUE INDEX "deployment_change_details_change_point_id_key" ON "deployment_change_details" ("change_point_id");
-- create index "deploymentchangedetails_tenant_id" to table: "deployment_change_details"
CREATE INDEX "deploymentchangedetails_tenant_id" ON "deployment_change_details" ("tenant_id");
-- create "discussion_comments" table
CREATE TABLE "discussion_comments" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "content" text NOT NULL, "tenant_id" bigint NOT NULL, "thread_id" uuid NOT NULL, "parent_id" uuid NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "discussion_comments_discussion_comments_parent" FOREIGN KEY ("parent_id") REFERENCES "discussion_comments" ("id") ON DELETE SET NULL);
-- create index "discussioncomment_tenant_id" to table: "discussion_comments"
CREATE INDEX "discussioncomment_tenant_id" ON "discussion_comments" ("tenant_id");
-- create "discussion_threads" table
CREATE TABLE "discussion_threads" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "resolution_state" character varying NULL, "resolved_at" timestamptz NULL, "resolution_note" text NULL, "tenant_id" bigint NOT NULL, "analysis_id" uuid NULL, "retrospective_id" uuid NULL, "user_id" uuid NOT NULL, "resolved_by_id" uuid NULL, "target_finding_id" uuid NULL, "target_entry_id" uuid NULL, "target_normalized_event_id" uuid NULL, "target_knowledge_entity_id" uuid NULL, "target_knowledge_relationship_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "discussion_thread_at_most_one_target" CHECK (num_nonnulls(target_finding_id, target_entry_id, target_knowledge_entity_id, target_knowledge_relationship_id, target_normalized_event_id) <= 1), CONSTRAINT "discussion_thread_exactly_one_owner" CHECK ((analysis_id IS NOT NULL AND retrospective_id IS NULL) OR (analysis_id IS NULL AND retrospective_id IS NOT NULL)), CONSTRAINT "discussion_thread_resolution_note_requires_resolution" CHECK (resolution_note IS NULL OR resolved_at IS NOT NULL), CONSTRAINT "discussion_thread_resolved_by_matches_resolved_at" CHECK ((resolved_at IS NULL) = (resolved_by_id IS NULL)));
-- create index "discussionthread_tenant_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id" ON "discussion_threads" ("tenant_id");
-- create index "discussionthread_tenant_id_target_finding_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id_target_finding_id" ON "discussion_threads" ("tenant_id", "target_finding_id");
-- create index "discussionthread_tenant_id_target_entry_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id_target_entry_id" ON "discussion_threads" ("tenant_id", "target_entry_id");
-- create index "discussionthread_tenant_id_target_knowledge_entity_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id_target_knowledge_entity_id" ON "discussion_threads" ("tenant_id", "target_knowledge_entity_id");
-- create index "discussionthread_tenant_id_target_knowledge_relationship_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id_target_knowledge_relationship_id" ON "discussion_threads" ("tenant_id", "target_knowledge_relationship_id");
-- create index "discussionthread_tenant_id_target_normalized_event_id" to table: "discussion_threads"
CREATE INDEX "discussionthread_tenant_id_target_normalized_event_id" ON "discussion_threads" ("tenant_id", "target_normalized_event_id");
-- create "documents" table
CREATE TABLE "documents" ("id" uuid NOT NULL, "content" bytea NOT NULL, "access_restricted" boolean NOT NULL DEFAULT false, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "document_tenant_id" to table: "documents"
CREATE INDEX "document_tenant_id" ON "documents" ("tenant_id");
-- create "document_accesses" table
CREATE TABLE "document_accesses" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "can_view" boolean NOT NULL DEFAULT false, "can_edit" boolean NOT NULL DEFAULT false, "can_manage" boolean NOT NULL DEFAULT false, "tenant_id" bigint NOT NULL, "document_id" uuid NOT NULL, "user_id" uuid NULL, "team_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "documentaccess_tenant_id" to table: "document_accesses"
CREATE INDEX "documentaccess_tenant_id" ON "document_accesses" ("tenant_id");
-- create "entity_health_assessments" table
CREATE TABLE "entity_health_assessments" ("id" uuid NOT NULL, "profile_version" bigint NOT NULL, "subject_entity_id" uuid NOT NULL, "kind" character varying NOT NULL, "config" jsonb NOT NULL, "verdict" character varying NOT NULL, "reasons" jsonb NOT NULL, "sufficient" boolean NOT NULL, "evidence" jsonb NOT NULL, "evidence_at" timestamptz NOT NULL, "recorded_at" timestamptz NOT NULL, "valid_until" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "profile_id" uuid NOT NULL, "check_id" uuid NOT NULL, "environment_id" uuid NOT NULL, "environment_segment_id" uuid NULL, "provider_read_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "entityhealthassessment_tenant_id" to table: "entity_health_assessments"
CREATE INDEX "entityhealthassessment_tenant_id" ON "entity_health_assessments" ("tenant_id");
-- create index "entityhealthassessment_tenant__e5ffadc92d7cb2e50837e61dd4a1b4ab" to table: "entity_health_assessments"
CREATE UNIQUE INDEX "entityhealthassessment_tenant__e5ffadc92d7cb2e50837e61dd4a1b4ab" ON "entity_health_assessments" ("tenant_id", "profile_id", "profile_version", "check_id", "evidence_at");
-- create index "entityhealthassessment_check_id_evidence_at" to table: "entity_health_assessments"
CREATE INDEX "entityhealthassessment_check_id_evidence_at" ON "entity_health_assessments" ("check_id", "evidence_at");
-- create index "entityhealthassessment_profile_id_evidence_at" to table: "entity_health_assessments"
CREATE INDEX "entityhealthassessment_profile_id_evidence_at" ON "entity_health_assessments" ("profile_id", "evidence_at");
-- create index "entityhealthassessment_recorded_at" to table: "entity_health_assessments"
CREATE INDEX "entityhealthassessment_recorded_at" ON "entity_health_assessments" ("recorded_at");
-- create index "entityhealthassessment_provider_read_id" to table: "entity_health_assessments"
CREATE INDEX "entityhealthassessment_provider_read_id" ON "entity_health_assessments" ("provider_read_id");
-- create "entity_health_checks" table
CREATE TABLE "entity_health_checks" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "name" character varying NOT NULL, "responsibility" text NULL, "kind" character varying NOT NULL, "config" jsonb NOT NULL, "attribution" jsonb NOT NULL, "invalidated_at" timestamptz NULL, "invalidation" character varying NULL, "next_due_at" timestamptz NULL, "claim_token" uuid NULL, "claim_expires_at" timestamptz NULL, "removed_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "profile_id" uuid NOT NULL, "environment_segment_id" uuid NULL, "integration_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "entity_health_check_claim" CHECK ((claim_token IS NULL) = (claim_expires_at IS NULL)), CONSTRAINT "entity_health_check_invalidation" CHECK ((invalidated_at IS NULL) = (invalidation IS NULL)));
-- create index "entityhealthcheck_tenant_id" to table: "entity_health_checks"
CREATE INDEX "entityhealthcheck_tenant_id" ON "entity_health_checks" ("tenant_id");
-- create index "entityhealthcheck_profile_id" to table: "entity_health_checks"
CREATE INDEX "entityhealthcheck_profile_id" ON "entity_health_checks" ("profile_id");
-- create index "entityhealthcheck_integration_id_claim_expires_at" to table: "entity_health_checks"
CREATE INDEX "entityhealthcheck_integration_id_claim_expires_at" ON "entity_health_checks" ("integration_id", "claim_expires_at");
-- create index "entityhealthcheck_environment_segment_id" to table: "entity_health_checks"
CREATE INDEX "entityhealthcheck_environment_segment_id" ON "entity_health_checks" ("environment_segment_id");
-- create "entity_health_profiles" table
CREATE TABLE "entity_health_profiles" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "enabled" boolean NOT NULL DEFAULT false, "version" bigint NOT NULL, "activated_at" timestamptz NULL, "retired_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NOT NULL, "environment_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "entity_health_profile_enabled_activated" CHECK (enabled = (activated_at IS NOT NULL)), CONSTRAINT "entity_health_profile_retired_disabled" CHECK (retired_at IS NULL OR NOT enabled));
-- create index "entityhealthprofile_tenant_id" to table: "entity_health_profiles"
CREATE INDEX "entityhealthprofile_tenant_id" ON "entity_health_profiles" ("tenant_id");
-- create index "entityhealthprofile_tenant_id__04ff45573189aeaa5cf1c90864cffe08" to table: "entity_health_profiles"
CREATE UNIQUE INDEX "entityhealthprofile_tenant_id__04ff45573189aeaa5cf1c90864cffe08" ON "entity_health_profiles" ("tenant_id", "knowledge_entity_id", "environment_id") WHERE retired_at IS NULL;
-- create index "entityhealthprofile_environment_id" to table: "entity_health_profiles"
CREATE INDEX "entityhealthprofile_environment_id" ON "entity_health_profiles" ("environment_id");
-- create "environments" table
CREATE TABLE "environments" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "display_name" character varying NOT NULL, "is_production" boolean NOT NULL, "watch_mode" character varying NOT NULL, "archived_at" timestamptz NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "environment_tenant_id" to table: "environments"
CREATE INDEX "environment_tenant_id" ON "environments" ("tenant_id");
-- create "environment_alias" table
CREATE TABLE "environment_alias" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "value" character varying NOT NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NOT NULL, "environment_segment_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "environmentalias_tenant_id" to table: "environment_alias"
CREATE INDEX "environmentalias_tenant_id" ON "environment_alias" ("tenant_id");
-- create index "environmentalias_tenant_id_value_environment" to table: "environment_alias"
CREATE UNIQUE INDEX "environmentalias_tenant_id_value_environment" ON "environment_alias" ("tenant_id", "value") WHERE environment_segment_id IS NULL;
-- create index "environmentalias_environment_id_value_segment" to table: "environment_alias"
CREATE UNIQUE INDEX "environmentalias_environment_id_value_segment" ON "environment_alias" ("environment_id", "value") WHERE environment_segment_id IS NOT NULL;
-- create index "environmentalias_environment_segment_id" to table: "environment_alias"
CREATE INDEX "environmentalias_environment_segment_id" ON "environment_alias" ("environment_segment_id");
-- create "environment_segments" table
CREATE TABLE "environment_segments" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "display_name" character varying NOT NULL, "archived_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NOT NULL, "parent_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "environment_segments_environment_segments_children" FOREIGN KEY ("parent_id") REFERENCES "environment_segments" ("id") ON DELETE NO ACTION);
-- create index "environmentsegment_tenant_id" to table: "environment_segments"
CREATE INDEX "environmentsegment_tenant_id" ON "environment_segments" ("tenant_id");
-- create index "environmentsegment_environment_id" to table: "environment_segments"
CREATE INDEX "environmentsegment_environment_id" ON "environment_segments" ("environment_id");
-- create index "environmentsegment_parent_id" to table: "environment_segments"
CREATE INDEX "environmentsegment_parent_id" ON "environment_segments" ("parent_id");
-- create "event_annotations" table
CREATE TABLE "event_annotations" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "minutes_occupied" bigint NOT NULL, "notes" text NOT NULL, "tags" jsonb NOT NULL, "tenant_id" bigint NOT NULL, "event_id" uuid NOT NULL, "creator_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "eventannotation_tenant_id" to table: "event_annotations"
CREATE INDEX "eventannotation_tenant_id" ON "event_annotations" ("tenant_id");
-- create "human_reports" table
CREATE TABLE "human_reports" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "title" character varying NOT NULL, "description" text NULL, "reported_at" timestamptz NOT NULL, "reference" character varying NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NOT NULL, "service_entity_id" uuid NULL, "reported_by_user_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "humanreport_tenant_id" to table: "human_reports"
CREATE INDEX "humanreport_tenant_id" ON "human_reports" ("tenant_id");
-- create index "humanreport_tenant_id_reference" to table: "human_reports"
CREATE UNIQUE INDEX "humanreport_tenant_id_reference" ON "human_reports" ("tenant_id", "reference");
-- create index "humanreport_tenant_id_service_entity_id" to table: "human_reports"
CREATE INDEX "humanreport_tenant_id_service_entity_id" ON "human_reports" ("tenant_id", "service_entity_id");
-- create "incidents" table
CREATE TABLE "incidents" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "archive_time" timestamptz NULL, "provider" character varying NULL, "provider_namespace" character varying NULL, "provider_resource_ref" character varying NULL, "number" bigint NOT NULL, "title" character varying NOT NULL, "summary" character varying NULL, "chat_channel_id" character varying NULL, "chat_details_message_id" character varying NULL, "opened_at" timestamptz NOT NULL, "response_state" character varying NOT NULL DEFAULT 'started', "resolved_at" timestamptz NULL, "provider_observed_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "severity_id" uuid NULL, "type_id" uuid NULL, "declared_by_id" uuid NULL, "system_analysis_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "provider_reference_all_or_none" CHECK (num_nulls(provider, provider_namespace, provider_resource_ref) IN (0, 3)));
-- create index "incidents_system_analysis_id_key" to table: "incidents"
CREATE UNIQUE INDEX "incidents_system_analysis_id_key" ON "incidents" ("system_analysis_id");
-- create index "incident_tenant_id" to table: "incidents"
CREATE INDEX "incident_tenant_id" ON "incidents" ("tenant_id");
-- create index "incidents_number_key" to table: "incidents"
CREATE UNIQUE INDEX "incidents_number_key" ON "incidents" ("tenant_id", "number");
-- create index "incident_tenant_id_provider_pr_e4fb4601770b428f6b576f6aa22e5155" to table: "incidents"
CREATE UNIQUE INDEX "incident_tenant_id_provider_pr_e4fb4601770b428f6b576f6aa22e5155" ON "incidents" ("tenant_id", "provider", "provider_namespace", "provider_resource_ref") WHERE provider IS NOT NULL;
-- create index "incident_tenant_id_chat_channel_id" to table: "incidents"
CREATE UNIQUE INDEX "incident_tenant_id_chat_channel_id" ON "incidents" ("tenant_id", "chat_channel_id") WHERE chat_channel_id IS NOT NULL;
-- create "incident_changes" table
CREATE TABLE "incident_changes" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "role" character varying NOT NULL, "note" text NULL, "tenant_id" bigint NOT NULL, "incident_id" uuid NOT NULL, "change_point_id" uuid NULL, "change_proposal_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "incident_change_exactly_one_change" CHECK (num_nonnulls(change_point_id, change_proposal_id) = 1));
-- create index "incidentchange_tenant_id" to table: "incident_changes"
CREATE INDEX "incidentchange_tenant_id" ON "incident_changes" ("tenant_id");
-- create index "incidentchange_incident_id_change_point_id" to table: "incident_changes"
CREATE UNIQUE INDEX "incidentchange_incident_id_change_point_id" ON "incident_changes" ("incident_id", "change_point_id") WHERE change_point_id IS NOT NULL;
-- create index "incidentchange_incident_id_change_proposal_id" to table: "incident_changes"
CREATE UNIQUE INDEX "incidentchange_incident_id_change_proposal_id" ON "incident_changes" ("incident_id", "change_proposal_id") WHERE change_proposal_id IS NOT NULL;
-- create index "incidentchange_tenant_id_change_point_id" to table: "incident_changes"
CREATE INDEX "incidentchange_tenant_id_change_point_id" ON "incident_changes" ("tenant_id", "change_point_id");
-- create "incident_debriefs" table
CREATE TABLE "incident_debriefs" ("id" uuid NOT NULL, "required" boolean NOT NULL, "started" boolean NOT NULL, "incident_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentdebrief_tenant_id" to table: "incident_debriefs"
CREATE INDEX "incidentdebrief_tenant_id" ON "incident_debriefs" ("tenant_id");
-- create "incident_debrief_messages" table
CREATE TABLE "incident_debrief_messages" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "type" character varying NOT NULL, "requested_tool" character varying NULL, "body" text NOT NULL, "debrief_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "question_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "incidentdebriefmessage_tenant_id" to table: "incident_debrief_messages"
CREATE INDEX "incidentdebriefmessage_tenant_id" ON "incident_debrief_messages" ("tenant_id");
-- create "incident_debrief_questions" table
CREATE TABLE "incident_debrief_questions" ("id" uuid NOT NULL, "content" text NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentdebriefquestion_tenant_id" to table: "incident_debrief_questions"
CREATE INDEX "incidentdebriefquestion_tenant_id" ON "incident_debrief_questions" ("tenant_id");
-- create "incident_debrief_suggestions" table
CREATE TABLE "incident_debrief_suggestions" ("id" uuid NOT NULL, "content" text NOT NULL, "incident_debrief_suggestions" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentdebriefsuggestion_tenant_id" to table: "incident_debrief_suggestions"
CREATE INDEX "incidentdebriefsuggestion_tenant_id" ON "incident_debrief_suggestions" ("tenant_id");
-- create "incident_fields" table
CREATE TABLE "incident_fields" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentfield_tenant_id" to table: "incident_fields"
CREATE INDEX "incidentfield_tenant_id" ON "incident_fields" ("tenant_id");
-- create "incident_field_options" table
CREATE TABLE "incident_field_options" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "type" character varying NOT NULL, "value" character varying NOT NULL, "incident_field_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentfieldoption_tenant_id" to table: "incident_field_options"
CREATE INDEX "incidentfieldoption_tenant_id" ON "incident_field_options" ("tenant_id");
-- create "incident_impacts" table
CREATE TABLE "incident_impacts" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "source" character varying NULL, "note" text NULL, "tenant_id" bigint NOT NULL, "incident_id" uuid NOT NULL, "knowledge_entity_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentimpact_tenant_id" to table: "incident_impacts"
CREATE INDEX "incidentimpact_tenant_id" ON "incident_impacts" ("tenant_id");
-- create index "incidentimpact_tenant_id_incident_id_knowledge_entity_id" to table: "incident_impacts"
CREATE UNIQUE INDEX "incidentimpact_tenant_id_incident_id_knowledge_entity_id" ON "incident_impacts" ("tenant_id", "incident_id", "knowledge_entity_id");
-- create index "incidentimpact_tenant_id_knowledge_entity_id" to table: "incident_impacts"
CREATE INDEX "incidentimpact_tenant_id_knowledge_entity_id" ON "incident_impacts" ("tenant_id", "knowledge_entity_id");
-- create "incident_links" table
CREATE TABLE "incident_links" ("id" bigint NOT NULL GENERATED BY DEFAULT AS IDENTITY, "link_type" character varying NOT NULL, "description" character varying NULL, "tenant_id" bigint NOT NULL, "incident_id" uuid NOT NULL, "linked_incident_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentlink_tenant_id" to table: "incident_links"
CREATE INDEX "incidentlink_tenant_id" ON "incident_links" ("tenant_id");
-- create index "incidentlink_incident_id_linked_incident_id" to table: "incident_links"
CREATE UNIQUE INDEX "incidentlink_incident_id_linked_incident_id" ON "incident_links" ("incident_id", "linked_incident_id");
-- create "incident_milestones" table
CREATE TABLE "incident_milestones" ("id" uuid NOT NULL, "kind" character varying NOT NULL, "timestamp" timestamptz NOT NULL, "description" character varying NULL, "source" character varying NULL, "metadata" jsonb NULL, "incident_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "incidentmilestone_tenant_id" to table: "incident_milestones"
CREATE INDEX "incidentmilestone_tenant_id" ON "incident_milestones" ("tenant_id");
-- create "incident_roles" table
CREATE TABLE "incident_roles" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "max_assignees" bigint NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentrole_tenant_id" to table: "incident_roles"
CREATE INDEX "incidentrole_tenant_id" ON "incident_roles" ("tenant_id");
-- create "incident_role_assignments" table
CREATE TABLE "incident_role_assignments" ("id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "incident_id" uuid NOT NULL, "user_id" uuid NOT NULL, "role_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentroleassignment_tenant_id" to table: "incident_role_assignments"
CREATE INDEX "incidentroleassignment_tenant_id" ON "incident_role_assignments" ("tenant_id");
-- create index "incidentroleassignment_tenant_id_incident_id_user_id_role_id" to table: "incident_role_assignments"
CREATE UNIQUE INDEX "incidentroleassignment_tenant_id_incident_id_user_id_role_id" ON "incident_role_assignments" ("tenant_id", "incident_id", "user_id", "role_id");
-- create "incident_severities" table
CREATE TABLE "incident_severities" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "rank" bigint NOT NULL, "color" character varying NULL, "description" character varying NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidentseverity_tenant_id" to table: "incident_severities"
CREATE INDEX "incidentseverity_tenant_id" ON "incident_severities" ("tenant_id");
-- create index "incidentseverity_tenant_id_name" to table: "incident_severities"
CREATE UNIQUE INDEX "incidentseverity_tenant_id_name" ON "incident_severities" ("tenant_id", "name");
-- create "incident_tags" table
CREATE TABLE "incident_tags" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "key" character varying NOT NULL, "value" character varying NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidenttag_tenant_id" to table: "incident_tags"
CREATE INDEX "incidenttag_tenant_id" ON "incident_tags" ("tenant_id");
-- create "incident_types" table
CREATE TABLE "incident_types" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "incidenttype_tenant_id" to table: "incident_types"
CREATE INDEX "incidenttype_tenant_id" ON "incident_types" ("tenant_id");
-- create index "incidenttype_tenant_id_name" to table: "incident_types"
CREATE UNIQUE INDEX "incidenttype_tenant_id_name" ON "incident_types" ("tenant_id", "name");
-- create "integrations" table
CREATE TABLE "integrations" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "name" character varying NOT NULL, "display_name" character varying NOT NULL, "provider_installation_ref" character varying NOT NULL, "authorization_id" uuid NOT NULL, "exclusive_target_ref" character varying NULL, "installation_config" bytea NOT NULL, "user_settings" jsonb NULL, "webhook_token_hash" bytea NULL, "tenant_id" bigint NOT NULL, "default_environment_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "integration_tenant_id" to table: "integrations"
CREATE INDEX "integration_tenant_id" ON "integrations" ("tenant_id");
-- create index "integration_tenant_id_provider_name_provider_installation_ref" to table: "integrations"
CREATE UNIQUE INDEX "integration_tenant_id_provider_name_provider_installation_ref" ON "integrations" ("tenant_id", "provider", "name", "provider_installation_ref");
-- create index "integration_tenant_id_provider_name" to table: "integrations"
CREATE INDEX "integration_tenant_id_provider_name" ON "integrations" ("tenant_id", "provider", "name");
-- create index "integrations_exclusive_target_key" to table: "integrations"
CREATE UNIQUE INDEX "integrations_exclusive_target_key" ON "integrations" ("provider", "name", "exclusive_target_ref");
-- create index "integrations_webhook_token_hash_key" to table: "integrations"
CREATE UNIQUE INDEX "integrations_webhook_token_hash_key" ON "integrations" ("tenant_id", "webhook_token_hash");
-- create index "integration_webhook_token_hash" to table: "integrations"
CREATE INDEX "integration_webhook_token_hash" ON "integrations" ("webhook_token_hash");
-- create index "integration_default_environment_id" to table: "integrations"
CREATE INDEX "integration_default_environment_id" ON "integrations" ("default_environment_id");
-- create "integration_activities" table
CREATE TABLE "integration_activities" ("id" uuid NOT NULL, "last_event_received_at" timestamptz NULL, "last_synced_at" timestamptz NULL, "unresolved_environment_events" bigint NOT NULL DEFAULT 0, "integration_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "integration_activities_integration_id_key" to table: "integration_activities"
CREATE UNIQUE INDEX "integration_activities_integration_id_key" ON "integration_activities" ("integration_id");
-- create index "integrationactivity_tenant_id" to table: "integration_activities"
CREATE INDEX "integrationactivity_tenant_id" ON "integration_activities" ("tenant_id");
-- create "integration_event_sync_cursors" table
CREATE TABLE "integration_event_sync_cursors" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider_event_source" character varying NOT NULL, "cursor" character varying NULL, "last_synced_at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "integrationeventsynccursor_tenant_id" to table: "integration_event_sync_cursors"
CREATE INDEX "integrationeventsynccursor_tenant_id" ON "integration_event_sync_cursors" ("tenant_id");
-- create index "integrationeventsynccursor_ten_a26c037e9b0ef05d669054c1b2d81229" to table: "integration_event_sync_cursors"
CREATE UNIQUE INDEX "integrationeventsynccursor_ten_a26c037e9b0ef05d669054c1b2d81229" ON "integration_event_sync_cursors" ("tenant_id", "integration_id", "provider_event_source");
-- create "integration_event_sync_runs" table
CREATE TABLE "integration_event_sync_runs" ("id" uuid NOT NULL, "provider_event_source_cursors" jsonb NULL, "sync_reason" character varying NOT NULL DEFAULT 'manual', "started_at" timestamptz NOT NULL, "finished_at" timestamptz NULL, "status" character varying NOT NULL, "events_pulled" bigint NOT NULL DEFAULT 0, "events_ingested" bigint NOT NULL DEFAULT 0, "duplicates" bigint NOT NULL DEFAULT 0, "failure_message" character varying NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "integrationeventsyncrun_tenant_id" to table: "integration_event_sync_runs"
CREATE INDEX "integrationeventsyncrun_tenant_id" ON "integration_event_sync_runs" ("tenant_id");
-- create index "integrationeventsyncrun_tenant_id_integration_id_started_at" to table: "integration_event_sync_runs"
CREATE INDEX "integrationeventsyncrun_tenant_id_integration_id_started_at" ON "integration_event_sync_runs" ("tenant_id", "integration_id", "started_at");
-- create index "integrationeventsyncrun_tenant_id_status_started_at" to table: "integration_event_sync_runs"
CREATE INDEX "integrationeventsyncrun_tenant_id_status_started_at" ON "integration_event_sync_runs" ("tenant_id", "status", "started_at");
-- create "integration_user_install_states" table
CREATE TABLE "integration_user_install_states" ("id" uuid NOT NULL, "integration_name" character varying NOT NULL, "expires_at" timestamptz NOT NULL, "oauth_state" character varying NOT NULL, "claimed_at" timestamptz NULL, "installation_target_configs" bytea NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "integrationuserinstallstate_tenant_id" to table: "integration_user_install_states"
CREATE INDEX "integrationuserinstallstate_tenant_id" ON "integration_user_install_states" ("tenant_id");
-- create index "integrationuserinstallstate_tenant_id_user_id_integration_name" to table: "integration_user_install_states"
CREATE UNIQUE INDEX "integrationuserinstallstate_tenant_id_user_id_integration_name" ON "integration_user_install_states" ("tenant_id", "user_id", "integration_name");
-- create "investigations" table
CREATE TABLE "investigations" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "started_automatically_at" timestamptz NULL, "agent_session_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "system_analysis_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "investigations_agent_session_id_key" to table: "investigations"
CREATE UNIQUE INDEX "investigations_agent_session_id_key" ON "investigations" ("agent_session_id");
-- create index "investigations_system_analysis_id_key" to table: "investigations"
CREATE UNIQUE INDEX "investigations_system_analysis_id_key" ON "investigations" ("system_analysis_id");
-- create index "investigation_tenant_id" to table: "investigations"
CREATE INDEX "investigation_tenant_id" ON "investigations" ("tenant_id");
-- create index "investigation_tenant_id_agent_session_id" to table: "investigations"
CREATE UNIQUE INDEX "investigation_tenant_id_agent_session_id" ON "investigations" ("tenant_id", "agent_session_id");
-- create index "investigation_tenant_id_system_analysis_id" to table: "investigations"
CREATE UNIQUE INDEX "investigation_tenant_id_system_analysis_id" ON "investigations" ("tenant_id", "system_analysis_id");
-- create "investigation_evidence_revisions" table
CREATE TABLE "investigation_evidence_revisions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "explanation" text NOT NULL, "key" character varying NOT NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "agent_turn_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "investigationevidencerevision_tenant_id" to table: "investigation_evidence_revisions"
CREATE INDEX "investigationevidencerevision_tenant_id" ON "investigation_evidence_revisions" ("tenant_id");
-- create index "investigationevidencerevision_tenant_id_investigation_id_key" to table: "investigation_evidence_revisions"
CREATE UNIQUE INDEX "investigationevidencerevision_tenant_id_investigation_id_key" ON "investigation_evidence_revisions" ("tenant_id", "investigation_id", "key");
-- create index "investigationevidencerevision_investigation_id_agent_turn_id" to table: "investigation_evidence_revisions"
CREATE INDEX "investigationevidencerevision_investigation_id_agent_turn_id" ON "investigation_evidence_revisions" ("investigation_id", "agent_turn_id");
-- create index "investigationevidencerevision_investigation_id_created_at_id" to table: "investigation_evidence_revisions"
CREATE INDEX "investigationevidencerevision_investigation_id_created_at_id" ON "investigation_evidence_revisions" ("investigation_id", "created_at", "id");
-- create "investigation_findings" table
CREATE TABLE "investigation_findings" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "key" character varying NOT NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "user_input_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "investigationfinding_tenant_id" to table: "investigation_findings"
CREATE INDEX "investigationfinding_tenant_id" ON "investigation_findings" ("tenant_id");
-- create index "investigationfinding_tenant_id_investigation_id_key" to table: "investigation_findings"
CREATE UNIQUE INDEX "investigationfinding_tenant_id_investigation_id_key" ON "investigation_findings" ("tenant_id", "investigation_id", "key");
-- create index "investigationfinding_tenant_id_user_input_id" to table: "investigation_findings"
CREATE UNIQUE INDEX "investigationfinding_tenant_id_user_input_id" ON "investigation_findings" ("tenant_id", "user_input_id");
-- create "investigation_finding_versions" table
CREATE TABLE "investigation_finding_versions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "fingerprint" character varying NOT NULL, "title" character varying NOT NULL, "body" text NOT NULL, "tenant_id" bigint NOT NULL, "finding_id" uuid NOT NULL, "agent_turn_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "investigationfindingversion_tenant_id" to table: "investigation_finding_versions"
CREATE INDEX "investigationfindingversion_tenant_id" ON "investigation_finding_versions" ("tenant_id");
-- create index "investigationfindingversion_tenant_id_agent_turn_id_fingerprint" to table: "investigation_finding_versions"
CREATE UNIQUE INDEX "investigationfindingversion_tenant_id_agent_turn_id_fingerprint" ON "investigation_finding_versions" ("tenant_id", "agent_turn_id", "fingerprint");
-- create index "investigationfindingversion_te_e72d38e02e22d53af5dd44d2db41a067" to table: "investigation_finding_versions"
CREATE INDEX "investigationfindingversion_te_e72d38e02e22d53af5dd44d2db41a067" ON "investigation_finding_versions" ("tenant_id", "finding_id", "agent_turn_id", "created_at", "id");
-- create "investigation_finding_version_links" table
CREATE TABLE "investigation_finding_version_links" ("id" uuid NOT NULL, "relation" character varying NOT NULL, "tenant_id" bigint NOT NULL, "source_version_id" uuid NOT NULL, "target_version_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "investigation_finding_version_link_distinct_versions" CHECK (source_version_id <> target_version_id));
-- create index "investigationfindingversionlink_tenant_id" to table: "investigation_finding_version_links"
CREATE INDEX "investigationfindingversionlink_tenant_id" ON "investigation_finding_version_links" ("tenant_id");
-- create index "investigationfindingversionlin_0ad2a45c15386608fb61877da208fca8" to table: "investigation_finding_version_links"
CREATE UNIQUE INDEX "investigationfindingversionlin_0ad2a45c15386608fb61877da208fca8" ON "investigation_finding_version_links" ("tenant_id", "source_version_id", "target_version_id", "relation");
-- create index "investigationfindingversionlink_tenant_id_target_version_id" to table: "investigation_finding_version_links"
CREATE INDEX "investigationfindingversionlink_tenant_id_target_version_id" ON "investigation_finding_version_links" ("tenant_id", "target_version_id");
-- create "investigation_hypotheses" table
CREATE TABLE "investigation_hypotheses" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "key" character varying NOT NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "investigationhypothesis_tenant_id" to table: "investigation_hypotheses"
CREATE INDEX "investigationhypothesis_tenant_id" ON "investigation_hypotheses" ("tenant_id");
-- create index "investigationhypothesis_tenant_id_investigation_id_key" to table: "investigation_hypotheses"
CREATE UNIQUE INDEX "investigationhypothesis_tenant_id_investigation_id_key" ON "investigation_hypotheses" ("tenant_id", "investigation_id", "key");
-- create "investigation_hypothesis_versions" table
CREATE TABLE "investigation_hypothesis_versions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "fingerprint" character varying NOT NULL, "title" character varying NOT NULL, "status" character varying NOT NULL, "justification" text NOT NULL, "tenant_id" bigint NOT NULL, "hypothesis_id" uuid NOT NULL, "agent_turn_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "investigationhypothesisversion_tenant_id" to table: "investigation_hypothesis_versions"
CREATE INDEX "investigationhypothesisversion_tenant_id" ON "investigation_hypothesis_versions" ("tenant_id");
-- create index "investigationhypothesisversion_fdb80fec734158f65dde879bc383a999" to table: "investigation_hypothesis_versions"
CREATE UNIQUE INDEX "investigationhypothesisversion_fdb80fec734158f65dde879bc383a999" ON "investigation_hypothesis_versions" ("tenant_id", "agent_turn_id", "fingerprint");
-- create index "investigationhypothesisversion_db06a0a5c6994f554178dd8d38713f02" to table: "investigation_hypothesis_versions"
CREATE INDEX "investigationhypothesisversion_db06a0a5c6994f554178dd8d38713f02" ON "investigation_hypothesis_versions" ("tenant_id", "hypothesis_id", "agent_turn_id", "created_at", "id");
-- create "investigation_output_references" table
CREATE TABLE "investigation_output_references" ("id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "report_id" uuid NULL, "finding_version_id" uuid NULL, "hypothesis_version_id" uuid NULL, "knowledge_evidence_id" uuid NULL, "provider_read_id" uuid NULL, "operational_learning_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "investigation_output_reference_exactly_one_owner" CHECK (num_nonnulls(report_id, finding_version_id, hypothesis_version_id) = 1), CONSTRAINT "investigation_output_reference_exactly_one_target" CHECK (num_nonnulls(knowledge_evidence_id, provider_read_id, operational_learning_id) = 1));
-- create index "investigationoutputreference_tenant_id" to table: "investigation_output_references"
CREATE INDEX "investigationoutputreference_tenant_id" ON "investigation_output_references" ("tenant_id");
-- create index "investigationoutputreference_tenant_id_report_id" to table: "investigation_output_references"
CREATE INDEX "investigationoutputreference_tenant_id_report_id" ON "investigation_output_references" ("tenant_id", "report_id");
-- create index "investigationoutputreference_tenant_id_finding_version_id" to table: "investigation_output_references"
CREATE INDEX "investigationoutputreference_tenant_id_finding_version_id" ON "investigation_output_references" ("tenant_id", "finding_version_id");
-- create index "investigationoutputreference_tenant_id_hypothesis_version_id" to table: "investigation_output_references"
CREATE INDEX "investigationoutputreference_tenant_id_hypothesis_version_id" ON "investigation_output_references" ("tenant_id", "hypothesis_version_id");
-- create "investigation_publication_intents" table
CREATE TABLE "investigation_publication_intents" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "attempt_id" uuid NOT NULL, "kind" character varying NOT NULL, "output_key" character varying NOT NULL, "expected_version_id" uuid NULL, "output_id" uuid NOT NULL, "fingerprint" character varying NOT NULL, "committed_at" timestamptz NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "agent_turn_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "investigationpublicationintent_tenant_id" to table: "investigation_publication_intents"
CREATE INDEX "investigationpublicationintent_tenant_id" ON "investigation_publication_intents" ("tenant_id");
-- create index "investigation_publication_intent_update_unique" to table: "investigation_publication_intents"
CREATE UNIQUE INDEX "investigation_publication_intent_update_unique" ON "investigation_publication_intents" ("tenant_id", "agent_turn_id", "kind", "output_key", "expected_version_id") WHERE expected_version_id IS NOT NULL;
-- create index "investigation_publication_intent_first_unique" to table: "investigation_publication_intents"
CREATE UNIQUE INDEX "investigation_publication_intent_first_unique" ON "investigation_publication_intents" ("tenant_id", "agent_turn_id", "kind", "output_key") WHERE expected_version_id IS NULL;
-- create index "investigationpublicationintent_tenant_id_output_id" to table: "investigation_publication_intents"
CREATE UNIQUE INDEX "investigationpublicationintent_tenant_id_output_id" ON "investigation_publication_intents" ("tenant_id", "output_id");
-- create "investigation_reports" table
CREATE TABLE "investigation_reports" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "fingerprint" character varying NOT NULL, "text" text NOT NULL, "summary" text NOT NULL DEFAULT '', "next_checks" jsonb NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "agent_turn_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "investigationreport_tenant_id" to table: "investigation_reports"
CREATE INDEX "investigationreport_tenant_id" ON "investigation_reports" ("tenant_id");
-- create index "investigationreport_tenant_id_agent_turn_id_fingerprint" to table: "investigation_reports"
CREATE UNIQUE INDEX "investigationreport_tenant_id_agent_turn_id_fingerprint" ON "investigation_reports" ("tenant_id", "agent_turn_id", "fingerprint");
-- create index "investigationreport_tenant_id__96fa32c834dcde34e610dab6be684a51" to table: "investigation_reports"
CREATE INDEX "investigationreport_tenant_id__96fa32c834dcde34e610dab6be684a51" ON "investigation_reports" ("tenant_id", "investigation_id", "agent_turn_id", "created_at", "id");
-- create "investigation_user_inputs" table
CREATE TABLE "investigation_user_inputs" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "text" text NOT NULL, "key" character varying NOT NULL, "investigation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, "agent_turn_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "investigationuserinput_tenant_id" to table: "investigation_user_inputs"
CREATE INDEX "investigationuserinput_tenant_id" ON "investigation_user_inputs" ("tenant_id");
-- create index "investigationuserinput_tenant_id_investigation_id_key" to table: "investigation_user_inputs"
CREATE UNIQUE INDEX "investigationuserinput_tenant_id_investigation_id_key" ON "investigation_user_inputs" ("tenant_id", "investigation_id", "key");
-- create index "investigationuserinput_tenant_id_investigation_id_agent_turn_id" to table: "investigation_user_inputs"
CREATE UNIQUE INDEX "investigationuserinput_tenant_id_investigation_id_agent_turn_id" ON "investigation_user_inputs" ("tenant_id", "investigation_id", "agent_turn_id");
-- create index "investigationuserinput_investigation_id_created_at_id" to table: "investigation_user_inputs"
CREATE INDEX "investigationuserinput_investigation_id_created_at_id" ON "investigation_user_inputs" ("investigation_id", "created_at", "id");
-- create "knowledge_entities" table
CREATE TABLE "knowledge_entities" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "state" jsonb NULL, "state_sources" jsonb NULL, "state_effective_at" timestamptz NULL, "last_observed_at" timestamptz NULL, "withdrawn_at" timestamptz NULL, "expires_at" timestamptz NULL, "category" character varying NOT NULL, "kind" character varying NOT NULL, "parent_is_fallback" boolean NOT NULL DEFAULT false, "tenant_id" bigint NOT NULL, "merged_into_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "knowledge_entities_knowledge_entities_redirects" FOREIGN KEY ("merged_into_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, CONSTRAINT "not_merged_into_itself" CHECK (merged_into_id <> id));
-- create index "knowledgeentity_tenant_id" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id" ON "knowledge_entities" ("tenant_id");
-- create index "knowledgeentity_tenant_id_merged_into_id" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id_merged_into_id" ON "knowledge_entities" ("tenant_id", "merged_into_id");
-- create index "knowledgeentity_tenant_id_category_kind" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id_category_kind" ON "knowledge_entities" ("tenant_id", "category", "kind");
-- create index "knowledgeentity_tenant_id_kind_state_effective_at" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id_kind_state_effective_at" ON "knowledge_entities" ("tenant_id", "kind", "state_effective_at");
-- create index "knowledgeentity_tenant_id_withdrawn_at" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id_withdrawn_at" ON "knowledge_entities" ("tenant_id", "withdrawn_at");
-- create index "knowledgeentity_tenant_id_parent_is_fallback" to table: "knowledge_entities"
CREATE INDEX "knowledgeentity_tenant_id_parent_is_fallback" ON "knowledge_entities" ("tenant_id") WHERE parent_is_fallback;
-- create "knowledge_entity_linking_attributes" table
CREATE TABLE "knowledge_entity_linking_attributes" ("id" uuid NOT NULL, "attribute" character varying NOT NULL, "value" character varying NOT NULL, "tenant_id" bigint NOT NULL, "entity_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "knowledgeentitylinkingattribute_tenant_id" to table: "knowledge_entity_linking_attributes"
CREATE INDEX "knowledgeentitylinkingattribute_tenant_id" ON "knowledge_entity_linking_attributes" ("tenant_id");
-- create index "knowledgeentitylinkingattribute_tenant_id_attribute_value" to table: "knowledge_entity_linking_attributes"
CREATE UNIQUE INDEX "knowledgeentitylinkingattribute_tenant_id_attribute_value" ON "knowledge_entity_linking_attributes" ("tenant_id", "attribute", "value");
-- create index "knowledgeentitylinkingattribute_tenant_id_entity_id" to table: "knowledge_entity_linking_attributes"
CREATE INDEX "knowledgeentitylinkingattribute_tenant_id_entity_id" ON "knowledge_entity_linking_attributes" ("tenant_id", "entity_id");
-- create "knowledge_evidences" table
CREATE TABLE "knowledge_evidences" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "kind" character varying NOT NULL, "assertion" character varying NOT NULL, "effective_at" timestamptz NOT NULL, "subject_state" jsonb NOT NULL, "state_mode" character varying NOT NULL DEFAULT 'merge', "reobserved_at" timestamptz NULL, "expires_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "event_id" uuid NOT NULL, "subject_alias_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "knowledgeevidence_tenant_id" to table: "knowledge_evidences"
CREATE INDEX "knowledgeevidence_tenant_id" ON "knowledge_evidences" ("tenant_id");
-- create index "knowledgeevidence_tenant_id_event_id_subject_alias_id" to table: "knowledge_evidences"
CREATE UNIQUE INDEX "knowledgeevidence_tenant_id_event_id_subject_alias_id" ON "knowledge_evidences" ("tenant_id", "event_id", "subject_alias_id");
-- create index "knowledgeevidence_tenant_id_subject_alias_id_effective_at" to table: "knowledge_evidences"
CREATE INDEX "knowledgeevidence_tenant_id_subject_alias_id_effective_at" ON "knowledge_evidences" ("tenant_id", "subject_alias_id", "effective_at");
-- create index "knowledgeevidence_tenant_id_event_id" to table: "knowledge_evidences"
CREATE INDEX "knowledgeevidence_tenant_id_event_id" ON "knowledge_evidences" ("tenant_id", "event_id");
-- create "knowledge_proposals" table
CREATE TABLE "knowledge_proposals" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "category" character varying NOT NULL, "kind" character varying NOT NULL, "attribute" character varying NOT NULL, "value_a" character varying NOT NULL, "value_b" character varying NOT NULL, "status" character varying NOT NULL DEFAULT 'pending', "origin" character varying NOT NULL, "rationale" character varying NOT NULL, "tenant_id" bigint NOT NULL, "evidence_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "knowledgeproposal_tenant_id" to table: "knowledge_proposals"
CREATE INDEX "knowledgeproposal_tenant_id" ON "knowledge_proposals" ("tenant_id");
-- create index "knowledgeproposal_tenant_id_attribute_value_a_value_b" to table: "knowledge_proposals"
CREATE UNIQUE INDEX "knowledgeproposal_tenant_id_attribute_value_a_value_b" ON "knowledge_proposals" ("tenant_id", "attribute", "value_a", "value_b");
-- create index "knowledgeproposal_tenant_id_status" to table: "knowledge_proposals"
CREATE INDEX "knowledgeproposal_tenant_id_status" ON "knowledge_proposals" ("tenant_id", "status");
-- create "knowledge_proposal_decisions" table
CREATE TABLE "knowledge_proposal_decisions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "status" character varying NOT NULL, "tenant_id" bigint NOT NULL, "proposal_id" uuid NOT NULL, "user_id" uuid NOT NULL, "implied_by_proposal_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "knowledgeproposaldecision_tenant_id" to table: "knowledge_proposal_decisions"
CREATE INDEX "knowledgeproposaldecision_tenant_id" ON "knowledge_proposal_decisions" ("tenant_id");
-- create index "knowledgeproposaldecision_tenant_id_proposal_id" to table: "knowledge_proposal_decisions"
CREATE INDEX "knowledgeproposaldecision_tenant_id_proposal_id" ON "knowledge_proposal_decisions" ("tenant_id", "proposal_id");
-- create "knowledge_relationships" table
CREATE TABLE "knowledge_relationships" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "state" jsonb NULL, "state_sources" jsonb NULL, "state_effective_at" timestamptz NULL, "last_observed_at" timestamptz NULL, "withdrawn_at" timestamptz NULL, "expires_at" timestamptz NULL, "predicate" character varying NOT NULL, "is_parent" boolean NOT NULL DEFAULT false, "tenant_id" bigint NOT NULL, "source_entity_id" uuid NOT NULL, "target_entity_id" uuid NOT NULL, "merged_into_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "knowledge_relationships_knowledge_relationships_redirects" FOREIGN KEY ("merged_into_id") REFERENCES "knowledge_relationships" ("id") ON DELETE NO ACTION, CONSTRAINT "knowledge_relationship_parent_is_contains" CHECK (NOT is_parent OR (predicate = 'contains' AND source_entity_id <> target_entity_id)), CONSTRAINT "knowledge_relationship_redirect_not_parent" CHECK (NOT (is_parent AND merged_into_id IS NOT NULL)), CONSTRAINT "not_merged_into_itself" CHECK (merged_into_id <> id));
-- create index "knowledgerelationship_tenant_id" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id" ON "knowledge_relationships" ("tenant_id");
-- create index "knowledgerelationship_tenant_id_merged_into_id" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id_merged_into_id" ON "knowledge_relationships" ("tenant_id", "merged_into_id");
-- create index "knowledgerelationship_tenant_i_370206a4e66194249f2742322d3eefc0" to table: "knowledge_relationships"
CREATE UNIQUE INDEX "knowledgerelationship_tenant_i_370206a4e66194249f2742322d3eefc0" ON "knowledge_relationships" ("tenant_id", "predicate", "source_entity_id", "target_entity_id");
-- create index "knowledgerelationship_tenant_id_source_entity_id" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id_source_entity_id" ON "knowledge_relationships" ("tenant_id", "source_entity_id");
-- create index "knowledgerelationship_tenant_id_target_entity_id" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id_target_entity_id" ON "knowledge_relationships" ("tenant_id", "target_entity_id");
-- create index "knowledgerelationship_tenant_id_target_entity_id_is_parent" to table: "knowledge_relationships"
CREATE UNIQUE INDEX "knowledgerelationship_tenant_id_target_entity_id_is_parent" ON "knowledge_relationships" ("tenant_id", "target_entity_id") WHERE is_parent;
-- create index "knowledgerelationship_tenant_id_predicate" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id_predicate" ON "knowledge_relationships" ("tenant_id", "predicate");
-- create index "knowledgerelationship_tenant_id_withdrawn_at" to table: "knowledge_relationships"
CREATE INDEX "knowledgerelationship_tenant_id_withdrawn_at" ON "knowledge_relationships" ("tenant_id", "withdrawn_at");
-- create "knowledge_subject_alias" table
CREATE TABLE "knowledge_subject_alias" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "provider_namespace" character varying NOT NULL, "provider_resource_ref" character varying NOT NULL, "subject_kind" character varying NOT NULL, "authority" smallint NOT NULL, "state" jsonb NULL, "first_observed_at" timestamptz NULL, "last_observed_at" timestamptz NULL, "withdrawn_at" timestamptz NULL, "expires_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "entity_id" uuid NULL, "relationship_id" uuid NULL, "merged_by_proposal_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "knowledge_subject_alias_authority_defined" CHECK (authority IN (10, 20)), CONSTRAINT "knowledge_subject_alias_exactly_one_subject" CHECK ((subject_kind = 'entity' AND entity_id IS NOT NULL AND relationship_id IS NULL) OR (subject_kind = 'relationship' AND relationship_id IS NOT NULL AND entity_id IS NULL)));
-- create index "knowledgesubjectalias_tenant_id" to table: "knowledge_subject_alias"
CREATE INDEX "knowledgesubjectalias_tenant_id" ON "knowledge_subject_alias" ("tenant_id");
-- create index "knowledgesubjectalias_tenant_i_63224b308164c14d49a6ab9ee6e09fbf" to table: "knowledge_subject_alias"
CREATE UNIQUE INDEX "knowledgesubjectalias_tenant_i_63224b308164c14d49a6ab9ee6e09fbf" ON "knowledge_subject_alias" ("tenant_id", "provider", "provider_namespace", "provider_resource_ref");
-- create index "knowledgesubjectalias_tenant_id_entity_id" to table: "knowledge_subject_alias"
CREATE INDEX "knowledgesubjectalias_tenant_id_entity_id" ON "knowledge_subject_alias" ("tenant_id", "entity_id");
-- create index "knowledgesubjectalias_tenant_id_relationship_id" to table: "knowledge_subject_alias"
CREATE INDEX "knowledgesubjectalias_tenant_id_relationship_id" ON "knowledge_subject_alias" ("tenant_id", "relationship_id");
-- create "learning_contradictions" table
CREATE TABLE "learning_contradictions" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "observation_keys" jsonb NOT NULL, "rationale" text NOT NULL, "proposed_body" text NULL, "evidence_refs" jsonb NOT NULL, "tenant_id" bigint NOT NULL, "operational_learning_id" uuid NOT NULL, "extraction_run_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "learningcontradiction_tenant_id" to table: "learning_contradictions"
CREATE INDEX "learningcontradiction_tenant_id" ON "learning_contradictions" ("tenant_id");
-- create index "learningcontradiction_tenant_id_operational_learning_id" to table: "learning_contradictions"
CREATE INDEX "learningcontradiction_tenant_id_operational_learning_id" ON "learning_contradictions" ("tenant_id", "operational_learning_id");
-- create "learning_extraction_runs" table
CREATE TABLE "learning_extraction_runs" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "source_kind" character varying NOT NULL, "source_id" uuid NOT NULL, "evidence_watermark" timestamptz NOT NULL, "observation_key" character varying NOT NULL, "status" character varying NOT NULL DEFAULT 'pending', "attempts" bigint NOT NULL DEFAULT 0, "error" text NULL, "deferred_until" timestamptz NULL, "decisions_json" jsonb NOT NULL, "tenant_id" bigint NOT NULL, "agent_turn_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "learningextractionrun_tenant_id" to table: "learning_extraction_runs"
CREATE INDEX "learningextractionrun_tenant_id" ON "learning_extraction_runs" ("tenant_id");
-- create index "learningextractionrun_tenant_id_source_kind_source_id" to table: "learning_extraction_runs"
CREATE UNIQUE INDEX "learningextractionrun_tenant_id_source_kind_source_id" ON "learning_extraction_runs" ("tenant_id", "source_kind", "source_id");
-- create index "learningextractionrun_agent_turn_id" to table: "learning_extraction_runs"
CREATE UNIQUE INDEX "learningextractionrun_agent_turn_id" ON "learning_extraction_runs" ("agent_turn_id");
-- create "meeting_schedules" table
CREATE TABLE "meeting_schedules" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "description" character varying NULL, "begin_minute" bigint NOT NULL, "duration_minutes" bigint NOT NULL, "start_date" timestamptz NOT NULL, "repeats" character varying NOT NULL, "repetition_step" bigint NOT NULL DEFAULT 1, "week_days" jsonb NULL, "monthly_on" character varying NULL, "until_date" timestamptz NULL, "num_repetitions" bigint NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "meetingschedule_tenant_id" to table: "meeting_schedules"
CREATE INDEX "meetingschedule_tenant_id" ON "meeting_schedules" ("tenant_id");
-- create "meeting_sessions" table
CREATE TABLE "meeting_sessions" ("id" uuid NOT NULL, "title" character varying NOT NULL, "started_at" timestamptz NOT NULL, "ended_at" timestamptz NULL, "document_name" character varying NOT NULL, "tenant_id" bigint NOT NULL, "meeting_session_schedule" uuid NULL, PRIMARY KEY ("id"));
-- create index "meetingsession_tenant_id" to table: "meeting_sessions"
CREATE INDEX "meetingsession_tenant_id" ON "meeting_sessions" ("tenant_id");
-- create "normalized_events" table
CREATE TABLE "normalized_events" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "provider_namespace" character varying NOT NULL, "provider_resource_ref" character varying NOT NULL, "kind" character varying NOT NULL, "provider_event_source" character varying NOT NULL, "provider_event_ref" character varying NOT NULL, "attributes" jsonb NOT NULL, "occurred_at" timestamptz NOT NULL, "last_occurred_at" timestamptz NOT NULL, "received_at" timestamptz NOT NULL, "failed_at" timestamptz NULL, "failure_reason" character varying NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "normalizedevent_tenant_id" to table: "normalized_events"
CREATE INDEX "normalizedevent_tenant_id" ON "normalized_events" ("tenant_id");
-- create index "normalizedevent_tenant_id_prov_90f96a3ac3cd6b50b4760368ebb3367b" to table: "normalized_events"
CREATE UNIQUE INDEX "normalizedevent_tenant_id_prov_90f96a3ac3cd6b50b4760368ebb3367b" ON "normalized_events" ("tenant_id", "provider", "provider_namespace", "provider_event_source", "provider_event_ref", "provider_resource_ref");
-- create index "normalizedevent_tenant_id_prov_10dd43e74e4eae61bb4f932ebd007126" to table: "normalized_events"
CREATE INDEX "normalizedevent_tenant_id_prov_10dd43e74e4eae61bb4f932ebd007126" ON "normalized_events" ("tenant_id", "provider", "provider_namespace", "provider_event_source", "occurred_at");
-- create index "normalizedevent_tenant_id_integration_id_received_at" to table: "normalized_events"
CREATE INDEX "normalizedevent_tenant_id_integration_id_received_at" ON "normalized_events" ("tenant_id", "integration_id", "received_at");
-- create index "normalizedevent_tenant_id_prov_cffa050c0ed31d266373e2e51db9bbcd" to table: "normalized_events"
CREATE INDEX "normalizedevent_tenant_id_prov_cffa050c0ed31d266373e2e51db9bbcd" ON "normalized_events" ("tenant_id", "provider", "provider_namespace", "provider_resource_ref");
-- create "normalized_event_projections" table
CREATE TABLE "normalized_event_projections" ("id" uuid NOT NULL, "completed_at" timestamptz NOT NULL, "skipped_refs" jsonb NOT NULL, "event_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "normalizedeventprojection_tenant_id" to table: "normalized_event_projections"
CREATE INDEX "normalizedeventprojection_tenant_id" ON "normalized_event_projections" ("tenant_id");
-- create index "normalized_event_projections_event_id_key" to table: "normalized_event_projections"
CREATE UNIQUE INDEX "normalized_event_projections_event_id_key" ON "normalized_event_projections" ("tenant_id", "event_id");
-- create "normalized_event_projection_entities" table
CREATE TABLE "normalized_event_projection_entities" ("id" uuid NOT NULL, "domain_entity_kind" character varying NOT NULL, "domain_entity_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "projection_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "normalizedeventprojectionentity_tenant_id" to table: "normalized_event_projection_entities"
CREATE INDEX "normalizedeventprojectionentity_tenant_id" ON "normalized_event_projection_entities" ("tenant_id");
-- create index "normalizedeventprojectionentit_c718476dd9d036e6af978d9d5e89f380" to table: "normalized_event_projection_entities"
CREATE UNIQUE INDEX "normalizedeventprojectionentit_c718476dd9d036e6af978d9d5e89f380" ON "normalized_event_projection_entities" ("tenant_id", "projection_id", "domain_entity_id");
-- create index "normalizedeventprojectionentity_tenant_id_domain_entity_kind" to table: "normalized_event_projection_entities"
CREATE INDEX "normalizedeventprojectionentity_tenant_id_domain_entity_kind" ON "normalized_event_projection_entities" ("tenant_id", "domain_entity_kind");
-- create "observation_scopes" table
CREATE TABLE "observation_scopes" ("id" uuid NOT NULL, "revision" bigint NOT NULL, "broad" boolean NOT NULL, "alert_episode_id" uuid NULL, "human_report_id" uuid NULL, "tenant_id" bigint NOT NULL, "watch_finding_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "observation_scope_exactly_one_reference" CHECK (num_nonnulls(alert_episode_id, watch_finding_id, human_report_id) = 1), CONSTRAINT "observation_scope_revision_nonnegative" CHECK (revision >= 0));
-- create index "observation_scopes_alert_episode_id_key" to table: "observation_scopes"
CREATE UNIQUE INDEX "observation_scopes_alert_episode_id_key" ON "observation_scopes" ("alert_episode_id");
-- create index "observation_scopes_human_report_id_key" to table: "observation_scopes"
CREATE UNIQUE INDEX "observation_scopes_human_report_id_key" ON "observation_scopes" ("human_report_id");
-- create index "observation_scopes_watch_finding_id_key" to table: "observation_scopes"
CREATE UNIQUE INDEX "observation_scopes_watch_finding_id_key" ON "observation_scopes" ("watch_finding_id");
-- create index "observationscope_tenant_id" to table: "observation_scopes"
CREATE INDEX "observationscope_tenant_id" ON "observation_scopes" ("tenant_id");
-- create "observation_scope_entities" table
CREATE TABLE "observation_scope_entities" ("id" uuid NOT NULL, "scope_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "observationscopeentity_tenant_id" to table: "observation_scope_entities"
CREATE INDEX "observationscopeentity_tenant_id" ON "observation_scope_entities" ("tenant_id");
-- create index "observationscopeentity_tenant_id_scope_id_knowledge_entity_id" to table: "observation_scope_entities"
CREATE UNIQUE INDEX "observationscopeentity_tenant_id_scope_id_knowledge_entity_id" ON "observation_scope_entities" ("tenant_id", "scope_id", "knowledge_entity_id");
-- create index "observationscopeentity_tenant_id_knowledge_entity_id" to table: "observation_scope_entities"
CREATE INDEX "observationscopeentity_tenant_id_knowledge_entity_id" ON "observation_scope_entities" ("tenant_id", "knowledge_entity_id");
-- create "observation_sources" table
CREATE TABLE "observation_sources" ("id" uuid NOT NULL, "attention_level" character varying NOT NULL DEFAULT 'default', "attention_set_at" timestamptz NULL, "alert_definition_id" uuid NULL, "auto_watch_definition_id" uuid NULL, "tenant_id" bigint NOT NULL, "attention_set_by_user_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "observation_source_exactly_one_reference" CHECK (num_nonnulls(alert_definition_id, auto_watch_definition_id) = 1));
-- create index "observation_sources_alert_definition_id_key" to table: "observation_sources"
CREATE UNIQUE INDEX "observation_sources_alert_definition_id_key" ON "observation_sources" ("alert_definition_id");
-- create index "observation_sources_auto_watch_definition_id_key" to table: "observation_sources"
CREATE UNIQUE INDEX "observation_sources_auto_watch_definition_id_key" ON "observation_sources" ("auto_watch_definition_id");
-- create index "observationsource_tenant_id" to table: "observation_sources"
CREATE INDEX "observationsource_tenant_id" ON "observation_sources" ("tenant_id");
-- create "oncall_handover_templates" table
CREATE TABLE "oncall_handover_templates" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "contents" bytea NOT NULL, "is_default" boolean NOT NULL DEFAULT false, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "oncallhandovertemplate_tenant_id" to table: "oncall_handover_templates"
CREATE INDEX "oncallhandovertemplate_tenant_id" ON "oncall_handover_templates" ("tenant_id");
-- create "oncall_rosters" table
CREATE TABLE "oncall_rosters" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "slug" character varying NOT NULL, "timezone" character varying NULL, "chat_handle" character varying NULL, "chat_channel_id" character varying NULL, "handover_template_id" uuid NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "oncallroster_tenant_id" to table: "oncall_rosters"
CREATE INDEX "oncallroster_tenant_id" ON "oncall_rosters" ("tenant_id");
-- create index "oncall_rosters_slug_key" to table: "oncall_rosters"
CREATE UNIQUE INDEX "oncall_rosters_slug_key" ON "oncall_rosters" ("tenant_id", "slug");
-- create "oncall_roster_metrics" table
CREATE TABLE "oncall_roster_metrics" ("id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "roster_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "oncallrostermetrics_tenant_id" to table: "oncall_roster_metrics"
CREATE INDEX "oncallrostermetrics_tenant_id" ON "oncall_roster_metrics" ("tenant_id");
-- create "oncall_schedules" table
CREATE TABLE "oncall_schedules" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "name" character varying NOT NULL, "timezone" character varying NULL, "roster_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "oncallschedule_tenant_id" to table: "oncall_schedules"
CREATE INDEX "oncallschedule_tenant_id" ON "oncall_schedules" ("tenant_id");
-- create "oncall_schedule_participants" table
CREATE TABLE "oncall_schedule_participants" ("id" uuid NOT NULL, "index" bigint NOT NULL, "schedule_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "oncallscheduleparticipant_tenant_id" to table: "oncall_schedule_participants"
CREATE INDEX "oncallscheduleparticipant_tenant_id" ON "oncall_schedule_participants" ("tenant_id");
-- create "oncall_shifts" table
CREATE TABLE "oncall_shifts" ("id" uuid NOT NULL, "role" character varying NULL DEFAULT 'primary', "start_at" timestamptz NOT NULL, "end_at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, "roster_id" uuid NOT NULL, "primary_shift_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "oncall_shifts_oncall_shifts_primary_shift" FOREIGN KEY ("primary_shift_id") REFERENCES "oncall_shifts" ("id") ON DELETE SET NULL);
-- create index "oncall_shifts_primary_shift_id_key" to table: "oncall_shifts"
CREATE UNIQUE INDEX "oncall_shifts_primary_shift_id_key" ON "oncall_shifts" ("primary_shift_id");
-- create index "oncallshift_tenant_id" to table: "oncall_shifts"
CREATE INDEX "oncallshift_tenant_id" ON "oncall_shifts" ("tenant_id");
-- create "oncall_shift_handovers" table
CREATE TABLE "oncall_shift_handovers" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "reminder_sent" boolean NOT NULL DEFAULT false, "sent_at" timestamptz NULL, "contents" bytea NOT NULL, "shift_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "oncall_shift_handovers_shift_id_key" to table: "oncall_shift_handovers"
CREATE UNIQUE INDEX "oncall_shift_handovers_shift_id_key" ON "oncall_shift_handovers" ("shift_id");
-- create index "oncallshifthandover_tenant_id" to table: "oncall_shift_handovers"
CREATE INDEX "oncallshifthandover_tenant_id" ON "oncall_shift_handovers" ("tenant_id");
-- create "oncall_shift_metrics" table
CREATE TABLE "oncall_shift_metrics" ("id" uuid NOT NULL, "updated_at" timestamptz NOT NULL, "burden_score" real NOT NULL, "event_frequency" real NOT NULL, "life_impact" real NOT NULL, "time_impact" real NOT NULL, "response_requirements" real NOT NULL, "isolation" real NOT NULL, "incidents_total" real NOT NULL, "incident_response_time" real NOT NULL, "events_total" real NOT NULL, "alerts_total" real NOT NULL, "interrupts_total" real NOT NULL, "interrupts_night" real NOT NULL, "interrupts_business_hours" real NOT NULL, "shift_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "oncall_shift_metrics_shift_id_key" to table: "oncall_shift_metrics"
CREATE UNIQUE INDEX "oncall_shift_metrics_shift_id_key" ON "oncall_shift_metrics" ("shift_id");
-- create index "oncallshiftmetrics_tenant_id" to table: "oncall_shift_metrics"
CREATE INDEX "oncallshiftmetrics_tenant_id" ON "oncall_shift_metrics" ("tenant_id");
-- create "operational_learnings" table
CREATE TABLE "operational_learnings" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "kind" character varying NOT NULL, "origin" character varying NOT NULL, "body" text NOT NULL, "applicability_conditions" text NULL, "status" character varying NOT NULL DEFAULT 'active', "retired_at" timestamptz NULL, "retired_reason" text NULL, "confirmed_at" timestamptz NULL, "disputed_at" timestamptz NULL, "last_verified_at" timestamptz NOT NULL, "corroboration_count" bigint NOT NULL DEFAULT 0, "tenant_id" bigint NOT NULL, "environment_id" uuid NULL, "playbook_id" uuid NULL, "author_user_id" uuid NULL, "superseded_by_id" uuid NULL, "retired_by_user_id" uuid NULL, "confirmed_by_user_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "operational_learnings_operational_learnings_superseded_by" FOREIGN KEY ("superseded_by_id") REFERENCES "operational_learnings" ("id") ON DELETE SET NULL, CONSTRAINT "operational_learning_body_length" CHECK (char_length(body) BETWEEN 1 AND 2000), CONSTRAINT "operational_learning_human_has_author" CHECK ((origin = 'human') = (author_user_id IS NOT NULL)), CONSTRAINT "operational_learning_not_superseded_self" CHECK (superseded_by_id <> id), CONSTRAINT "operational_learning_retired_at_set" CHECK ((status = 'retired') = (retired_at IS NOT NULL)));
-- create index "operational_learnings_superseded_by_id_key" to table: "operational_learnings"
CREATE UNIQUE INDEX "operational_learnings_superseded_by_id_key" ON "operational_learnings" ("superseded_by_id");
-- create index "operationallearning_tenant_id" to table: "operational_learnings"
CREATE INDEX "operationallearning_tenant_id" ON "operational_learnings" ("tenant_id");
-- create index "operationallearning_tenant_id_status_last_verified_at" to table: "operational_learnings"
CREATE INDEX "operationallearning_tenant_id_status_last_verified_at" ON "operational_learnings" ("tenant_id", "status", "last_verified_at");
-- create "operational_learning_evidences" table
CREATE TABLE "operational_learning_evidences" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "observation_key" character varying NOT NULL, "cited_provider_read_ids" jsonb NOT NULL, "cited_change_point_ids" jsonb NOT NULL, "tenant_id" bigint NOT NULL, "learning_id" uuid NOT NULL, "provider_read_id" uuid NULL, "knowledge_evidence_id" uuid NULL, "situation_id" uuid NULL, "incident_id" uuid NULL, "change_point_id" uuid NULL, "watch_id" uuid NULL, "normalized_event_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "operational_learning_evidence_exactly_one_reference" CHECK (num_nonnulls(provider_read_id, knowledge_evidence_id, situation_id, incident_id, change_point_id, watch_id, normalized_event_id) = 1));
-- create index "operationallearningevidence_tenant_id" to table: "operational_learning_evidences"
CREATE INDEX "operationallearningevidence_tenant_id" ON "operational_learning_evidences" ("tenant_id");
-- create index "operationallearningevidence_te_0595b05b09190ee1364179b0612bd2c7" to table: "operational_learning_evidences"
CREATE UNIQUE INDEX "operationallearningevidence_te_0595b05b09190ee1364179b0612bd2c7" ON "operational_learning_evidences" ("tenant_id", "learning_id", "observation_key");
-- create "operational_learning_subjects" table
CREATE TABLE "operational_learning_subjects" ("id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "learning_id" uuid NOT NULL, "knowledge_entity_id" uuid NULL, "knowledge_relationship_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "operational_learning_subject_exactly_one_subject" CHECK (num_nonnulls(knowledge_entity_id, knowledge_relationship_id) = 1));
-- create index "operationallearningsubject_tenant_id" to table: "operational_learning_subjects"
CREATE INDEX "operationallearningsubject_tenant_id" ON "operational_learning_subjects" ("tenant_id");
-- create index "operationallearningsubject_ten_6944ef2f3b3c809bba54e01b45fed4aa" to table: "operational_learning_subjects"
CREATE UNIQUE INDEX "operationallearningsubject_ten_6944ef2f3b3c809bba54e01b45fed4aa" ON "operational_learning_subjects" ("tenant_id", "learning_id", "knowledge_entity_id");
-- create index "operationallearningsubject_ten_f40fa71e7a63a6a972bc0638779360ec" to table: "operational_learning_subjects"
CREATE UNIQUE INDEX "operationallearningsubject_ten_f40fa71e7a63a6a972bc0638779360ec" ON "operational_learning_subjects" ("tenant_id", "learning_id", "knowledge_relationship_id");
-- create index "operationallearningsubject_tenant_id_knowledge_entity_id" to table: "operational_learning_subjects"
CREATE INDEX "operationallearningsubject_tenant_id_knowledge_entity_id" ON "operational_learning_subjects" ("tenant_id", "knowledge_entity_id");
-- create index "operationallearningsubject_tenant_id_knowledge_relationship_id" to table: "operational_learning_subjects"
CREATE INDEX "operationallearningsubject_tenant_id_knowledge_relationship_id" ON "operational_learning_subjects" ("tenant_id", "knowledge_relationship_id");
-- create "organizations" table
CREATE TABLE "organizations" ("id" uuid NOT NULL, "auth_provider_id" character varying NOT NULL, "name" character varying NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "organization_tenant_id" to table: "organizations"
CREATE INDEX "organization_tenant_id" ON "organizations" ("tenant_id");
-- create index "organization_tenant_id_auth_provider_id" to table: "organizations"
CREATE UNIQUE INDEX "organization_tenant_id_auth_provider_id" ON "organizations" ("tenant_id", "auth_provider_id");
-- create "organization_preferences" table
CREATE TABLE "organization_preferences" ("id" uuid NOT NULL, "initial_setup_at" timestamptz NULL, "enable_incident_management" boolean NOT NULL DEFAULT false, "timezone" character varying NULL, "organization_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "organization_preferences_organization_id_key" to table: "organization_preferences"
CREATE UNIQUE INDEX "organization_preferences_organization_id_key" ON "organization_preferences" ("organization_id");
-- create index "organizationpreferences_tenant_id" to table: "organization_preferences"
CREATE INDEX "organizationpreferences_tenant_id" ON "organization_preferences" ("tenant_id");
-- create "outcome_verifications" table
CREATE TABLE "outcome_verifications" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "observation_key" character varying NOT NULL, "recovery_verdict" character varying NOT NULL, "summary" text NULL, "evaluated_at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "watch_id" uuid NULL, "situation_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "outcome_verification_has_source" CHECK (watch_id IS NOT NULL OR situation_id IS NOT NULL));
-- create index "outcomeverification_tenant_id" to table: "outcome_verifications"
CREATE INDEX "outcomeverification_tenant_id" ON "outcome_verifications" ("tenant_id");
-- create index "outcomeverification_watch_id" to table: "outcome_verifications"
CREATE UNIQUE INDEX "outcomeverification_watch_id" ON "outcome_verifications" ("watch_id");
-- create index "outcomeverification_stated_situation" to table: "outcome_verifications"
CREATE UNIQUE INDEX "outcomeverification_stated_situation" ON "outcome_verifications" ("situation_id") WHERE watch_id IS NULL;
-- create "playbooks" table
CREATE TABLE "playbooks" ("id" uuid NOT NULL, "title" character varying NOT NULL, "content" bytea NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "playbook_tenant_id" to table: "playbooks"
CREATE INDEX "playbook_tenant_id" ON "playbooks" ("tenant_id");
-- create "provider_reads" table
CREATE TABLE "provider_reads" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "agent_turn_attempt_id" uuid NULL, "tool_name" character varying NOT NULL, "input" jsonb NOT NULL, "status" character varying NOT NULL DEFAULT 'running', "read" jsonb NULL, "highlight" jsonb NULL, "highlight_pruned_at" timestamptz NULL, "error" character varying NULL, "finished_at" timestamptz NULL, "agent_turn_id" uuid NULL, "tenant_id" bigint NOT NULL, "agent_session_id" uuid NULL, "subject_entity_id" uuid NULL, "integration_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "provider_read_session_has_turn" CHECK ((agent_session_id IS NULL) = (agent_turn_id IS NULL)), CONSTRAINT "provider_read_turn_has_attempt" CHECK ((agent_turn_id IS NULL) = (agent_turn_attempt_id IS NULL)));
-- create index "providerread_tenant_id" to table: "provider_reads"
CREATE INDEX "providerread_tenant_id" ON "provider_reads" ("tenant_id");
-- create index "providerread_agent_turn_id" to table: "provider_reads"
CREATE INDEX "providerread_agent_turn_id" ON "provider_reads" ("agent_turn_id");
-- create "retrospectives" table
CREATE TABLE "retrospectives" ("id" uuid NOT NULL, "state" character varying NOT NULL, "closed_at" timestamptz NULL, "skip_reason" text NULL, "document_id" uuid NOT NULL, "incident_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "owner_id" uuid NULL, "closed_by_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "retrospectives_document_id_key" to table: "retrospectives"
CREATE UNIQUE INDEX "retrospectives_document_id_key" ON "retrospectives" ("document_id");
-- create index "retrospectives_incident_id_key" to table: "retrospectives"
CREATE UNIQUE INDEX "retrospectives_incident_id_key" ON "retrospectives" ("incident_id");
-- create index "retrospective_tenant_id" to table: "retrospectives"
CREATE INDEX "retrospective_tenant_id" ON "retrospectives" ("tenant_id");
-- create "reviews" table
CREATE TABLE "reviews" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "state" character varying NOT NULL, "feedback" text NULL, "message_failed_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "retrospective_id" uuid NULL, "analysis_entry_id" uuid NULL, "comment_id" uuid NULL, "requester_id" uuid NOT NULL, "reviewer_id" uuid NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "review_exactly_one_subject" CHECK (num_nonnulls(retrospective_id, analysis_entry_id) = 1));
-- create index "review_tenant_id" to table: "reviews"
CREATE INDEX "review_tenant_id" ON "reviews" ("tenant_id");
-- create index "review_tenant_id_retrospective_id_reviewer_id" to table: "reviews"
CREATE UNIQUE INDEX "review_tenant_id_retrospective_id_reviewer_id" ON "reviews" ("tenant_id", "retrospective_id", "reviewer_id");
-- create "review_items" table
CREATE TABLE "review_items" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "status" character varying NOT NULL DEFAULT 'pending', "flag_rationale" text NULL, "flag_proposed_body" text NULL, "resolved_at" timestamptz NULL, "resolution_note" text NULL, "tenant_id" bigint NOT NULL, "operational_learning_id" uuid NOT NULL, "flagged_by_user_id" uuid NULL, "resolved_by_user_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "review_item_flag_has_user" CHECK ((flag_rationale IS NULL AND flag_proposed_body IS NULL) OR flagged_by_user_id IS NOT NULL));
-- create index "reviewitem_tenant_id" to table: "review_items"
CREATE INDEX "reviewitem_tenant_id" ON "review_items" ("tenant_id");
-- create index "reviewitem_tenant_id_operational_learning_id" to table: "review_items"
CREATE UNIQUE INDEX "reviewitem_tenant_id_operational_learning_id" ON "review_items" ("tenant_id", "operational_learning_id") WHERE ((status)::text = 'pending'::text);
-- create index "reviewitem_tenant_id_status_created_at" to table: "review_items"
CREATE INDEX "reviewitem_tenant_id_status_created_at" ON "review_items" ("tenant_id", "status", "created_at");
-- create "sequence_counters" table
CREATE TABLE "sequence_counters" ("id" uuid NOT NULL, "kind" character varying NOT NULL, "value" bigint NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "sequencecounter_tenant_id" to table: "sequence_counters"
CREATE INDEX "sequencecounter_tenant_id" ON "sequence_counters" ("tenant_id");
-- create index "sequence_counters_kind_key" to table: "sequence_counters"
CREATE UNIQUE INDEX "sequence_counters_kind_key" ON "sequence_counters" ("tenant_id", "kind");
-- create "situations" table
CREATE TABLE "situations" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "number" bigint NOT NULL, "title" character varying NOT NULL, "summary" text NULL, "opened_at" timestamptz NOT NULL, "raised_at" timestamptz NULL, "muted_at" timestamptz NULL, "mute_reason" character varying NULL, "hold_until" timestamptz NULL, "closed_at" timestamptz NULL, "close_reason" character varying NULL, "investigation_not_started_reason" character varying NULL, "tenant_id" bigint NOT NULL, "environment_id" uuid NOT NULL, "investigation_id" uuid NULL, "merged_into_id" uuid NULL, "declared_incident_id" uuid NULL, "system_analysis_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "situations_situations_merged_sources" FOREIGN KEY ("merged_into_id") REFERENCES "situations" ("id") ON DELETE NO ACTION, CONSTRAINT "situation_merged_into_exactly_when_merged" CHECK ((close_reason IS NOT DISTINCT FROM 'merged') = (merged_into_id IS NOT NULL)));
-- create index "situations_system_analysis_id_key" to table: "situations"
CREATE UNIQUE INDEX "situations_system_analysis_id_key" ON "situations" ("system_analysis_id");
-- create index "situation_tenant_id" to table: "situations"
CREATE INDEX "situation_tenant_id" ON "situations" ("tenant_id");
-- create index "situations_number_key" to table: "situations"
CREATE UNIQUE INDEX "situations_number_key" ON "situations" ("tenant_id", "number");
-- create index "situation_tenant_id_opened_at" to table: "situations"
CREATE INDEX "situation_tenant_id_opened_at" ON "situations" ("tenant_id", "opened_at");
-- create index "situation_tenant_id_closed_at" to table: "situations"
CREATE INDEX "situation_tenant_id_closed_at" ON "situations" ("tenant_id", "closed_at");
-- create index "situation_tenant_id_investigation_id" to table: "situations"
CREATE INDEX "situation_tenant_id_investigation_id" ON "situations" ("tenant_id", "investigation_id");
-- create index "situation_tenant_id_merged_into_id" to table: "situations"
CREATE INDEX "situation_tenant_id_merged_into_id" ON "situations" ("tenant_id", "merged_into_id");
-- create index "situation_declared_incident_id" to table: "situations"
CREATE UNIQUE INDEX "situation_declared_incident_id" ON "situations" ("declared_incident_id");
-- create "situation_actions" table
CREATE TABLE "situation_actions" ("id" uuid NOT NULL, "action" character varying NOT NULL, "reason" character varying NULL, "at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "situation_id" uuid NOT NULL, "user_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "situationaction_tenant_id" to table: "situation_actions"
CREATE INDEX "situationaction_tenant_id" ON "situation_actions" ("tenant_id");
-- create index "situationaction_tenant_id_situation_id_at" to table: "situation_actions"
CREATE INDEX "situationaction_tenant_id_situation_id_at" ON "situation_actions" ("tenant_id", "situation_id", "at");
-- create "situation_judgments" table
CREATE TABLE "situation_judgments" ("id" uuid NOT NULL, "judged_at" timestamptz NOT NULL, "outcome" character varying NOT NULL, "decision" character varying NOT NULL, "reasons" jsonb NOT NULL, "cited_reasons" jsonb NOT NULL, "facts" jsonb NOT NULL, "explanation" text NOT NULL, "judge" character varying NOT NULL, "fingerprint" character varying NOT NULL, "tenant_id" bigint NOT NULL, "situation_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "situationjudgment_tenant_id" to table: "situation_judgments"
CREATE INDEX "situationjudgment_tenant_id" ON "situation_judgments" ("tenant_id");
-- create index "situationjudgment_tenant_id_situation_id_judged_at" to table: "situation_judgments"
CREATE INDEX "situationjudgment_tenant_id_situation_id_judged_at" ON "situation_judgments" ("tenant_id", "situation_id", "judged_at");
-- create "situation_notices" table
CREATE TABLE "situation_notices" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "channel_id" character varying NOT NULL, "channel_name" character varying NULL, "message_ref" character varying NULL, "permalink" character varying NULL, "shown_digest" character varying NULL, "status" character varying NOT NULL DEFAULT 'sending', "error" character varying NULL, "last_attempt_at" timestamptz NULL, "situation_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "situationnotice_tenant_id" to table: "situation_notices"
CREATE INDEX "situationnotice_tenant_id" ON "situation_notices" ("tenant_id");
-- create index "situationnotice_tenant_id_situation_id_integration_id" to table: "situation_notices"
CREATE UNIQUE INDEX "situationnotice_tenant_id_situation_id_integration_id" ON "situation_notices" ("tenant_id", "situation_id", "integration_id");
-- create index "situationnotice_integration_id_channel_id_created_at" to table: "situation_notices"
CREATE INDEX "situationnotice_integration_id_channel_id_created_at" ON "situation_notices" ("integration_id", "channel_id", "created_at");
-- create "situation_observations" table
CREATE TABLE "situation_observations" ("id" uuid NOT NULL, "attached_at" timestamptz NOT NULL, "match_explanation" text NULL, "observed_revision" bigint NOT NULL DEFAULT 0, "alert_episode_id" uuid NULL, "human_report_id" uuid NULL, "tenant_id" bigint NOT NULL, "situation_id" uuid NOT NULL, "observation_group_id" uuid NULL, "observation_source_id" uuid NULL, "watch_finding_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "situation_observation_exactly_one_reference" CHECK (num_nonnulls(alert_episode_id, watch_finding_id, human_report_id) = 1), CONSTRAINT "situation_observation_observed_revision_nonnegative" CHECK (observed_revision >= 0));
-- create index "situationobservation_tenant_id" to table: "situation_observations"
CREATE INDEX "situationobservation_tenant_id" ON "situation_observations" ("tenant_id");
-- create index "situationobservation_tenant_id_situation_id_alert_episode_id" to table: "situation_observations"
CREATE UNIQUE INDEX "situationobservation_tenant_id_situation_id_alert_episode_id" ON "situation_observations" ("tenant_id", "situation_id", "alert_episode_id");
-- create index "situationobservation_tenant_id_alert_episode_id" to table: "situation_observations"
CREATE INDEX "situationobservation_tenant_id_alert_episode_id" ON "situation_observations" ("tenant_id", "alert_episode_id");
-- create index "situationobservation_tenant_id_situation_id_watch_finding_id" to table: "situation_observations"
CREATE UNIQUE INDEX "situationobservation_tenant_id_situation_id_watch_finding_id" ON "situation_observations" ("tenant_id", "situation_id", "watch_finding_id");
-- create index "situationobservation_tenant_id_watch_finding_id" to table: "situation_observations"
CREATE INDEX "situationobservation_tenant_id_watch_finding_id" ON "situation_observations" ("tenant_id", "watch_finding_id");
-- create index "situationobservation_human_report_id" to table: "situation_observations"
CREATE UNIQUE INDEX "situationobservation_human_report_id" ON "situation_observations" ("human_report_id");
-- create index "situationobservation_tenant_id_observation_source_id" to table: "situation_observations"
CREATE INDEX "situationobservation_tenant_id_observation_source_id" ON "situation_observations" ("tenant_id", "observation_source_id");
-- create "situation_observation_groups" table
CREATE TABLE "situation_observation_groups" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "title" character varying NOT NULL, "body" text NULL, "tenant_id" bigint NOT NULL, "situation_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "situationobservationgroup_tenant_id" to table: "situation_observation_groups"
CREATE INDEX "situationobservationgroup_tenant_id" ON "situation_observation_groups" ("tenant_id");
-- create "system_analyses" table
CREATE TABLE "system_analyses" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "reference_time" timestamptz NULL, "tenant_id" bigint NOT NULL, "scope_entity_id" uuid NULL, "subject_entity_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "systemanalysis_tenant_id" to table: "system_analyses"
CREATE INDEX "systemanalysis_tenant_id" ON "system_analyses" ("tenant_id");
-- create index "systemanalysis_tenant_id_scope_entity_id" to table: "system_analyses"
CREATE INDEX "systemanalysis_tenant_id_scope_entity_id" ON "system_analyses" ("tenant_id", "scope_entity_id");
-- create index "systemanalysis_tenant_id_subject_entity_id" to table: "system_analyses"
CREATE INDEX "systemanalysis_tenant_id_subject_entity_id" ON "system_analyses" ("tenant_id", "subject_entity_id");
-- create "system_analysis_entities" table
CREATE TABLE "system_analysis_entities" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "pos_x" double precision NULL, "pos_y" double precision NULL, "hidden" boolean NOT NULL DEFAULT false, "label_override" character varying NULL, "description_override" text NULL, "properties" jsonb NULL, "tenant_id" bigint NOT NULL, "analysis_id" uuid NOT NULL, "knowledge_entity_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "systemanalysisentity_tenant_id" to table: "system_analysis_entities"
CREATE INDEX "systemanalysisentity_tenant_id" ON "system_analysis_entities" ("tenant_id");
-- create index "systemanalysisentity_tenant_id_analysis_id_knowledge_entity_id" to table: "system_analysis_entities"
CREATE UNIQUE INDEX "systemanalysisentity_tenant_id_analysis_id_knowledge_entity_id" ON "system_analysis_entities" ("tenant_id", "analysis_id", "knowledge_entity_id");
-- create index "systemanalysisentity_tenant_id_knowledge_entity_id" to table: "system_analysis_entities"
CREATE INDEX "systemanalysisentity_tenant_id_knowledge_entity_id" ON "system_analysis_entities" ("tenant_id", "knowledge_entity_id");
-- create "system_analysis_entries" table
CREATE TABLE "system_analysis_entries" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "reference" character varying NULL, "kind" character varying NOT NULL, "occurred_at" timestamptz NULL, "sequence" bigint NOT NULL DEFAULT 0, "title" character varying NOT NULL, "body" text NULL, "version" bigint NOT NULL DEFAULT 1, "properties" jsonb NULL, "action_kind" character varying NULL, "action_origin" character varying NULL, "remedial_intent" character varying NULL, "tenant_id" bigint NOT NULL, "analysis_id" uuid NOT NULL, "author_id" uuid NULL, "change_point_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "system_analysis_entry_action_details" CHECK ((action_kind IS NULL AND action_origin IS NULL AND remedial_intent IS NULL AND change_point_id IS NULL) OR (kind = 'action' AND action_kind IS NOT NULL AND action_origin IS NOT NULL AND remedial_intent IS NOT NULL AND occurred_at IS NOT NULL)), CONSTRAINT "system_analysis_entry_observed_action_change_point" CHECK ((action_origin IS DISTINCT FROM 'observed') OR change_point_id IS NOT NULL));
-- create index "systemanalysisentry_tenant_id" to table: "system_analysis_entries"
CREATE INDEX "systemanalysisentry_tenant_id" ON "system_analysis_entries" ("tenant_id");
-- create index "systemanalysisentry_tenant_id_analysis_id_reference" to table: "system_analysis_entries"
CREATE UNIQUE INDEX "systemanalysisentry_tenant_id_analysis_id_reference" ON "system_analysis_entries" ("tenant_id", "analysis_id", "reference");
-- create index "systemanalysisentry_tenant_id_change_point_id" to table: "system_analysis_entries"
CREATE UNIQUE INDEX "systemanalysisentry_tenant_id_change_point_id" ON "system_analysis_entries" ("tenant_id", "change_point_id");
-- create index "systemanalysisentry_tenant_id_analysis_id_kind" to table: "system_analysis_entries"
CREATE INDEX "systemanalysisentry_tenant_id_analysis_id_kind" ON "system_analysis_entries" ("tenant_id", "analysis_id", "kind");
-- create index "systemanalysisentry_tenant_id_analysis_id_sequence" to table: "system_analysis_entries"
CREATE INDEX "systemanalysisentry_tenant_id_analysis_id_sequence" ON "system_analysis_entries" ("tenant_id", "analysis_id", "sequence");
-- create "system_analysis_entry_subjects" table
CREATE TABLE "system_analysis_entry_subjects" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "role" character varying NOT NULL, "tenant_id" bigint NOT NULL, "entry_id" uuid NOT NULL, "knowledge_entity_id" uuid NULL, "knowledge_relationship_id" uuid NULL, "knowledge_evidence_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "system_analysis_entry_subject_exactly_one_reference" CHECK (num_nonnulls(knowledge_entity_id, knowledge_relationship_id, knowledge_evidence_id) = 1));
-- create index "systemanalysisentrysubject_tenant_id" to table: "system_analysis_entry_subjects"
CREATE INDEX "systemanalysisentrysubject_tenant_id" ON "system_analysis_entry_subjects" ("tenant_id");
-- create index "systemanalysisentrysubject_ten_c4a21fbb3b9de2428569f66a19985134" to table: "system_analysis_entry_subjects"
CREATE UNIQUE INDEX "systemanalysisentrysubject_ten_c4a21fbb3b9de2428569f66a19985134" ON "system_analysis_entry_subjects" ("tenant_id", "entry_id", "knowledge_entity_id", "role");
-- create index "systemanalysisentrysubject_ten_dc808ec92a5050740e97559ed0829fef" to table: "system_analysis_entry_subjects"
CREATE UNIQUE INDEX "systemanalysisentrysubject_ten_dc808ec92a5050740e97559ed0829fef" ON "system_analysis_entry_subjects" ("tenant_id", "entry_id", "knowledge_relationship_id", "role");
-- create index "systemanalysisentrysubject_ten_dc57a3ba916d5e935c195e68bedc78ed" to table: "system_analysis_entry_subjects"
CREATE UNIQUE INDEX "systemanalysisentrysubject_ten_dc57a3ba916d5e935c195e68bedc78ed" ON "system_analysis_entry_subjects" ("tenant_id", "entry_id", "knowledge_evidence_id", "role");
-- create index "systemanalysisentrysubject_tenant_id_knowledge_entity_id" to table: "system_analysis_entry_subjects"
CREATE INDEX "systemanalysisentrysubject_tenant_id_knowledge_entity_id" ON "system_analysis_entry_subjects" ("tenant_id", "knowledge_entity_id");
-- create index "systemanalysisentrysubject_tenant_id_knowledge_relationship_id" to table: "system_analysis_entry_subjects"
CREATE INDEX "systemanalysisentrysubject_tenant_id_knowledge_relationship_id" ON "system_analysis_entry_subjects" ("tenant_id", "knowledge_relationship_id");
-- create index "systemanalysisentrysubject_tenant_id_knowledge_evidence_id" to table: "system_analysis_entry_subjects"
CREATE INDEX "systemanalysisentrysubject_tenant_id_knowledge_evidence_id" ON "system_analysis_entry_subjects" ("tenant_id", "knowledge_evidence_id");
-- create "system_analysis_relationships" table
CREATE TABLE "system_analysis_relationships" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "hidden" boolean NOT NULL DEFAULT false, "label_override" character varying NULL, "description_override" text NULL, "layout" jsonb NULL, "properties" jsonb NULL, "tenant_id" bigint NOT NULL, "analysis_id" uuid NOT NULL, "knowledge_relationship_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "systemanalysisrelationship_tenant_id" to table: "system_analysis_relationships"
CREATE INDEX "systemanalysisrelationship_tenant_id" ON "system_analysis_relationships" ("tenant_id");
-- create index "systemanalysisrelationship_ten_4ca9378453889ae93a25a749d875e2ed" to table: "system_analysis_relationships"
CREATE UNIQUE INDEX "systemanalysisrelationship_ten_4ca9378453889ae93a25a749d875e2ed" ON "system_analysis_relationships" ("tenant_id", "analysis_id", "knowledge_relationship_id");
-- create index "systemanalysisrelationship_tenant_id_knowledge_relationship_id" to table: "system_analysis_relationships"
CREATE INDEX "systemanalysisrelationship_tenant_id_knowledge_relationship_id" ON "system_analysis_relationships" ("tenant_id", "knowledge_relationship_id");
-- create "system_hazards" table
CREATE TABLE "system_hazards" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "title" character varying NOT NULL, "description" text NULL, "potential_consequences" text NULL, "status" character varying NOT NULL DEFAULT 'active', "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "systemhazard_tenant_id" to table: "system_hazards"
CREATE INDEX "systemhazard_tenant_id" ON "system_hazards" ("tenant_id");
-- create index "systemhazard_tenant_id_knowledge_entity_id" to table: "system_hazards"
CREATE UNIQUE INDEX "systemhazard_tenant_id_knowledge_entity_id" ON "system_hazards" ("tenant_id", "knowledge_entity_id");
-- create index "systemhazard_tenant_id_status_title" to table: "system_hazards"
CREATE INDEX "systemhazard_tenant_id_status_title" ON "system_hazards" ("tenant_id", "status", "title");
-- create "system_hazard_risk_assessments" table
CREATE TABLE "system_hazard_risk_assessments" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "revision" bigint NOT NULL, "likelihood" character varying NOT NULL, "consequence" character varying NOT NULL, "risk_level" character varying NOT NULL, "rationale" text NULL, "assessed_at" timestamptz NOT NULL, "system_hazard_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "systemhazardriskassessment_tenant_id" to table: "system_hazard_risk_assessments"
CREATE INDEX "systemhazardriskassessment_tenant_id" ON "system_hazard_risk_assessments" ("tenant_id");
-- create index "systemhazardriskassessment_tenant_id_system_hazard_id_revision" to table: "system_hazard_risk_assessments"
CREATE UNIQUE INDEX "systemhazardriskassessment_tenant_id_system_hazard_id_revision" ON "system_hazard_risk_assessments" ("tenant_id", "system_hazard_id", "revision");
-- create index "systemhazardriskassessment_ten_3bb6a9b3813ed776290ad4168177c7f1" to table: "system_hazard_risk_assessments"
CREATE INDEX "systemhazardriskassessment_ten_3bb6a9b3813ed776290ad4168177c7f1" ON "system_hazard_risk_assessments" ("tenant_id", "system_hazard_id", "assessed_at");
-- create "tasks" table
CREATE TABLE "tasks" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "archive_time" timestamptz NULL, "version" bigint NOT NULL DEFAULT 1, "title" character varying NOT NULL, "description" text NOT NULL DEFAULT '', "kind" character varying NOT NULL, "state" character varying NOT NULL DEFAULT 'open', "due_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "origin_entry_id" uuid NULL, "incident_id" uuid NULL, "assignee_id" uuid NULL, "creator_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "task_tenant_id" to table: "tasks"
CREATE INDEX "task_tenant_id" ON "tasks" ("tenant_id");
-- create "teams" table
CREATE TABLE "teams" ("id" uuid NOT NULL, "archive_time" timestamptz NULL, "slug" character varying NOT NULL, "name" character varying NOT NULL, "chat_channel_id" character varying NULL, "timezone" character varying NULL, "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "team_tenant_id" to table: "teams"
CREATE INDEX "team_tenant_id" ON "teams" ("tenant_id");
-- create index "team_tenant_id_knowledge_entity_id" to table: "teams"
CREATE UNIQUE INDEX "team_tenant_id_knowledge_entity_id" ON "teams" ("tenant_id", "knowledge_entity_id");
-- create index "teams_slug_key" to table: "teams"
CREATE UNIQUE INDEX "teams_slug_key" ON "teams" ("tenant_id", "slug");
-- create "team_memberships" table
CREATE TABLE "team_memberships" ("id" uuid NOT NULL, "role" character varying NOT NULL DEFAULT 'member', "tenant_id" bigint NOT NULL, "knowledge_relationship_id" uuid NULL, "team_id" uuid NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "teammembership_tenant_id" to table: "team_memberships"
CREATE INDEX "teammembership_tenant_id" ON "team_memberships" ("tenant_id");
-- create index "teammembership_tenant_id_knowledge_relationship_id" to table: "team_memberships"
CREATE UNIQUE INDEX "teammembership_tenant_id_knowledge_relationship_id" ON "team_memberships" ("tenant_id", "knowledge_relationship_id");
-- create index "teammembership_team_id_user_id" to table: "team_memberships"
CREATE UNIQUE INDEX "teammembership_team_id_user_id" ON "team_memberships" ("team_id", "user_id");
-- create "tenants" table
CREATE TABLE "tenants" ("id" bigint NOT NULL GENERATED BY DEFAULT AS IDENTITY, PRIMARY KEY ("id"));
-- create "tickets" table
CREATE TABLE "tickets" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "title" character varying NOT NULL, "reference" character varying NULL, "url" character varying NULL, "provider" character varying NULL, "provider_namespace" character varying NULL, "provider_resource_ref" character varying NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "ticket_tenant_id" to table: "tickets"
CREATE INDEX "ticket_tenant_id" ON "tickets" ("tenant_id");
-- create "unresolved_environment_alias" table
CREATE TABLE "unresolved_environment_alias" ("id" uuid NOT NULL, "value" character varying NOT NULL, "sample" character varying NOT NULL, "count" bigint NOT NULL, "last_seen_at" timestamptz NOT NULL, "tenant_id" bigint NOT NULL, "integration_id" uuid NOT NULL, "environment_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "unresolvedenvironmentalias_tenant_id" to table: "unresolved_environment_alias"
CREATE INDEX "unresolvedenvironmentalias_tenant_id" ON "unresolved_environment_alias" ("tenant_id");
-- create index "unresolvedenvironmentalias_integration_id_value_environment" to table: "unresolved_environment_alias"
CREATE UNIQUE INDEX "unresolvedenvironmentalias_integration_id_value_environment" ON "unresolved_environment_alias" ("integration_id", "value") WHERE environment_id IS NULL;
-- create index "unresolvedenvironmentalias_integration_id_value_segment" to table: "unresolved_environment_alias"
CREATE UNIQUE INDEX "unresolvedenvironmentalias_integration_id_value_segment" ON "unresolved_environment_alias" ("integration_id", "environment_id", "value") WHERE environment_id IS NOT NULL;
-- create index "unresolvedenvironmentalias_integration_id_last_seen_at" to table: "unresolved_environment_alias"
CREATE INDEX "unresolvedenvironmentalias_integration_id_last_seen_at" ON "unresolved_environment_alias" ("integration_id", "last_seen_at");
-- create index "unresolvedenvironmentalias_environment_id" to table: "unresolved_environment_alias"
CREATE INDEX "unresolvedenvironmentalias_environment_id" ON "unresolved_environment_alias" ("environment_id");
-- create "users" table
CREATE TABLE "users" ("id" uuid NOT NULL, "email" character varying NOT NULL, "name" character varying NOT NULL DEFAULT '', "chat_id" character varying NULL, "timezone" character varying NULL, "auth_provider_id" character varying NULL, "role" character varying NOT NULL DEFAULT 'member', "deactivated_at" timestamptz NULL, "tenant_id" bigint NOT NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "user_tenant_id" to table: "users"
CREATE INDEX "user_tenant_id" ON "users" ("tenant_id");
-- create index "user_tenant_id_knowledge_entity_id" to table: "users"
CREATE UNIQUE INDEX "user_tenant_id_knowledge_entity_id" ON "users" ("tenant_id", "knowledge_entity_id");
-- create index "user_tenant_id_auth_provider_id" to table: "users"
CREATE UNIQUE INDEX "user_tenant_id_auth_provider_id" ON "users" ("tenant_id", "auth_provider_id");
-- create index "user_tenant_id_email" to table: "users"
CREATE UNIQUE INDEX "user_tenant_id_email" ON "users" ("tenant_id", "email");
-- create "user_auth_sessions" table
CREATE TABLE "user_auth_sessions" ("id" uuid NOT NULL, "expires_at" timestamptz NOT NULL, "role" character varying NOT NULL DEFAULT 'member', "provider_refresh_token" bytea NULL, "tenant_id" bigint NOT NULL, "user_id" uuid NOT NULL, "organization_id" uuid NOT NULL, PRIMARY KEY ("id"));
-- create index "userauthsession_tenant_id" to table: "user_auth_sessions"
CREATE INDEX "userauthsession_tenant_id" ON "user_auth_sessions" ("tenant_id");
-- create "user_preferences" table
CREATE TABLE "user_preferences" ("id" uuid NOT NULL, "timezone_display" character varying NOT NULL DEFAULT 'user', "theme" character varying NOT NULL DEFAULT 'system', "time_format" character varying NOT NULL DEFAULT '24h', "user_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"));
-- create index "user_preferences_user_id_key" to table: "user_preferences"
CREATE UNIQUE INDEX "user_preferences_user_id_key" ON "user_preferences" ("user_id");
-- create index "userpreferences_tenant_id" to table: "user_preferences"
CREATE INDEX "userpreferences_tenant_id" ON "user_preferences" ("tenant_id");
-- create "video_conferences" table
CREATE TABLE "video_conferences" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "provider" character varying NOT NULL, "external_id" character varying NULL, "join_url" character varying NOT NULL, "host_url" character varying NULL, "dial_in" character varying NULL, "passcode" character varying NULL, "status" character varying NOT NULL DEFAULT 'creating', "metadata" jsonb NULL, "created_by_integration" character varying NULL, "meeting_session_id" uuid NULL, "tenant_id" bigint NOT NULL, "incident_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "video_conferences_meeting_session_id_key" to table: "video_conferences"
CREATE UNIQUE INDEX "video_conferences_meeting_session_id_key" ON "video_conferences" ("meeting_session_id");
-- create index "videoconference_tenant_id" to table: "video_conferences"
CREATE INDEX "videoconference_tenant_id" ON "video_conferences" ("tenant_id");
-- create index "videoconference_incident_id_status" to table: "video_conferences"
CREATE INDEX "videoconference_incident_id_status" ON "video_conferences" ("incident_id", "status");
-- create index "videoconference_meeting_session_id_status" to table: "video_conferences"
CREATE INDEX "videoconference_meeting_session_id_status" ON "video_conferences" ("meeting_session_id", "status");
-- create "watches" table
CREATE TABLE "watches" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "starts_at" timestamptz NOT NULL, "ends_at" timestamptz NULL, "stop_reason" text NULL, "mode" character varying NOT NULL, "window_kind" character varying NULL, "baseline_start" timestamptz NOT NULL, "baseline_end" timestamptz NOT NULL, "eval_start" timestamptz NOT NULL, "eval_end" timestamptz NOT NULL, "eval_end_provisional" boolean NOT NULL DEFAULT false, "check_json" jsonb NOT NULL, "overlapping_change_point_ids" jsonb NOT NULL, "status" character varying NOT NULL DEFAULT 'watching', "confirmed_at" timestamptz NULL, "regression_finished_at" timestamptz NULL, "assessment_revision" bigint NOT NULL DEFAULT 0, "first_read_at" timestamptz NULL, "reads_consumed" bigint NOT NULL DEFAULT 0, "read_claim_id" uuid NULL, "read_claim_expires_at" timestamptz NULL, "read_job_id" bigint NULL, "reads_reserved" bigint NOT NULL DEFAULT 0, "retry_until" timestamptz NULL, "retry_phase" character varying NULL, "retry_range_start" timestamptz NULL, "retry_range_end" timestamptz NULL, "retry_reason" character varying NULL, "retry_settled_job_id" bigint NULL, "tenant_id" bigint NOT NULL, "change_point_id" uuid NULL, "auto_watch_definition_id" uuid NULL, "environment_id" uuid NULL, "knowledge_entity_id" uuid NULL, PRIMARY KEY ("id"), CONSTRAINT "watch_read_claim" CHECK ((read_claim_id IS NULL) = (read_claim_expires_at IS NULL)), CONSTRAINT "watch_reads_reserved" CHECK (reads_reserved = 0 OR read_claim_id IS NOT NULL), CONSTRAINT "watch_retry_hold_job" CHECK (retry_until IS NULL OR read_job_id IS NOT NULL), CONSTRAINT "watch_retry_hold_read" CHECK (num_nulls(retry_until, retry_phase, retry_range_start, retry_range_end, retry_reason) IN (0, 5)), CONSTRAINT "watch_scoped" CHECK (num_nonnulls(environment_id, knowledge_entity_id) >= 1));
-- create index "watch_tenant_id" to table: "watches"
CREATE INDEX "watch_tenant_id" ON "watches" ("tenant_id");
-- create index "watch_change_point_id_auto_watch_definition_id" to table: "watches"
CREATE UNIQUE INDEX "watch_change_point_id_auto_watch_definition_id" ON "watches" ("change_point_id", "auto_watch_definition_id");
-- create index "watch_auto_watch_definition_id_eval_start" to table: "watches"
CREATE INDEX "watch_auto_watch_definition_id_eval_start" ON "watches" ("auto_watch_definition_id", "eval_start");
-- create index "watch_tenant_id_environment_id" to table: "watches"
CREATE INDEX "watch_tenant_id_environment_id" ON "watches" ("tenant_id", "environment_id");
-- create index "watch_tenant_id_knowledge_entity_id" to table: "watches"
CREATE INDEX "watch_tenant_id_knowledge_entity_id" ON "watches" ("tenant_id", "knowledge_entity_id");
-- create "watch_check_results" table
CREATE TABLE "watch_check_results" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "phase" character varying NOT NULL, "bucket_start" timestamptz NOT NULL, "bucket_end" timestamptz NOT NULL, "status" character varying NOT NULL, "reason" character varying NULL, "values_json" jsonb NULL, "tenant_id" bigint NOT NULL, "watch_id" uuid NOT NULL, "provider_read_id" uuid NULL, PRIMARY KEY ("id"));
-- create index "watchcheckresult_tenant_id" to table: "watch_check_results"
CREATE INDEX "watchcheckresult_tenant_id" ON "watch_check_results" ("tenant_id");
-- create index "watchcheckresult_watch_id_phase_bucket_start" to table: "watch_check_results"
CREATE UNIQUE INDEX "watchcheckresult_watch_id_phase_bucket_start" ON "watch_check_results" ("watch_id", "phase", "bucket_start");
-- create index "watchcheckresult_provider_read_id" to table: "watch_check_results"
CREATE INDEX "watchcheckresult_provider_read_id" ON "watch_check_results" ("provider_read_id");
-- create "watch_findings" table
CREATE TABLE "watch_findings" ("id" uuid NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, "confirmed_at" timestamptz NOT NULL, "notice" character varying NOT NULL, "suppression_reason" character varying NULL, "watch_id" uuid NOT NULL, "tenant_id" bigint NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "watch_finding_suppression_reason" CHECK ((notice = 'suppressed') = (suppression_reason IS NOT NULL)));
-- create index "watch_findings_watch_id_key" to table: "watch_findings"
CREATE UNIQUE INDEX "watch_findings_watch_id_key" ON "watch_findings" ("watch_id");
-- create index "watchfinding_tenant_id" to table: "watch_findings"
CREATE INDEX "watchfinding_tenant_id" ON "watch_findings" ("tenant_id");
-- create "incident_situations" table
CREATE TABLE "incident_situations" ("incident_id" uuid NOT NULL, "situation_id" uuid NOT NULL, PRIMARY KEY ("incident_id", "situation_id"));
-- create "incident_field_selections" table
CREATE TABLE "incident_field_selections" ("incident_id" uuid NOT NULL, "incident_field_option_id" uuid NOT NULL, PRIMARY KEY ("incident_id", "incident_field_option_id"));
-- create "incident_tag_assignments" table
CREATE TABLE "incident_tag_assignments" ("incident_id" uuid NOT NULL, "incident_tag_id" uuid NOT NULL, PRIMARY KEY ("incident_id", "incident_tag_id"));
-- create "incident_debrief_question_incident_fields" table
CREATE TABLE "incident_debrief_question_incident_fields" ("incident_debrief_question_id" uuid NOT NULL, "incident_field_id" uuid NOT NULL, PRIMARY KEY ("incident_debrief_question_id", "incident_field_id"));
-- create "incident_debrief_question_incident_roles" table
CREATE TABLE "incident_debrief_question_incident_roles" ("incident_debrief_question_id" uuid NOT NULL, "incident_role_id" uuid NOT NULL, PRIMARY KEY ("incident_debrief_question_id", "incident_role_id"));
-- create "incident_debrief_question_incident_severities" table
CREATE TABLE "incident_debrief_question_incident_severities" ("incident_debrief_question_id" uuid NOT NULL, "incident_severity_id" uuid NOT NULL, PRIMARY KEY ("incident_debrief_question_id", "incident_severity_id"));
-- create "incident_debrief_question_incident_tags" table
CREATE TABLE "incident_debrief_question_incident_tags" ("incident_debrief_question_id" uuid NOT NULL, "incident_tag_id" uuid NOT NULL, PRIMARY KEY ("incident_debrief_question_id", "incident_tag_id"));
-- create "incident_debrief_question_incident_types" table
CREATE TABLE "incident_debrief_question_incident_types" ("incident_debrief_question_id" uuid NOT NULL, "incident_type_id" uuid NOT NULL, PRIMARY KEY ("incident_debrief_question_id", "incident_type_id"));
-- create "meeting_schedule_owning_team" table
CREATE TABLE "meeting_schedule_owning_team" ("meeting_schedule_id" uuid NOT NULL, "team_id" uuid NOT NULL, PRIMARY KEY ("meeting_schedule_id", "team_id"));
-- create "oncall_shift_handover_pinned_annotations" table
CREATE TABLE "oncall_shift_handover_pinned_annotations" ("oncall_shift_handover_id" uuid NOT NULL, "event_annotation_id" uuid NOT NULL, PRIMARY KEY ("oncall_shift_handover_id", "event_annotation_id"));
-- create "playbook_alert_definitions" table
CREATE TABLE "playbook_alert_definitions" ("playbook_id" uuid NOT NULL, "alert_definition_id" uuid NOT NULL, PRIMARY KEY ("playbook_id", "alert_definition_id"));
-- create "task_tickets" table
CREATE TABLE "task_tickets" ("task_id" uuid NOT NULL, "ticket_id" uuid NOT NULL, PRIMARY KEY ("task_id", "ticket_id"));
-- create "team_oncall_rosters" table
CREATE TABLE "team_oncall_rosters" ("team_id" uuid NOT NULL, "oncall_roster_id" uuid NOT NULL, PRIMARY KEY ("team_id", "oncall_roster_id"));
-- create "user_watched_oncall_rosters" table
CREATE TABLE "user_watched_oncall_rosters" ("user_id" uuid NOT NULL, "oncall_roster_id" uuid NOT NULL, PRIMARY KEY ("user_id", "oncall_roster_id"));
-- create "message_outbox" table
CREATE TABLE "message_outbox" ("offset" bigint NOT NULL GENERATED BY DEFAULT AS IDENTITY, "uuid" character varying NOT NULL, "payload" json NULL, "metadata" json NULL, "acked" boolean NOT NULL DEFAULT false, "created_at" timestamptz NOT NULL DEFAULT (CURRENT_TIMESTAMP), "tenant_id" bigint NULL, PRIMARY KEY ("offset"));
-- create index "message_outbox_tenant_id" to table: "message_outbox"
CREATE INDEX "message_outbox_tenant_id" ON "message_outbox" ("tenant_id");
-- modify "agent_access_tokens" table
ALTER TABLE "agent_access_tokens" ADD CONSTRAINT "agent_access_tokens_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "agent_access_tokens_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE;
-- modify "agent_artifacts" table
ALTER TABLE "agent_artifacts" ADD CONSTRAINT "agent_artifacts_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "agent_artifacts_agent_sessions_artifacts" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "agent_artifacts_agent_turns_artifacts" FOREIGN KEY ("last_agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE SET NULL;
-- modify "agent_messages" table
ALTER TABLE "agent_messages" ADD CONSTRAINT "agent_messages_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "agent_messages_agent_sessions_messages" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "agent_messages_agent_turns_messages" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION;
-- modify "agent_sessions" table
ALTER TABLE "agent_sessions" ADD CONSTRAINT "agent_sessions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "agent_session_bindings" table
ALTER TABLE "agent_session_bindings" ADD CONSTRAINT "agent_session_bindings_agent_sessions_bindings" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "agent_session_bindings_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "agent_session_bindings_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE SET NULL, ADD CONSTRAINT "agent_session_bindings_agent_turns_bindings" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE SET NULL;
-- modify "agent_turns" table
ALTER TABLE "agent_turns" ADD CONSTRAINT "agent_turns_agent_sessions_turns" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "agent_turns_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "agent_turns_agent_messages_input_message" FOREIGN KEY ("input_message_id") REFERENCES "agent_messages" ("id") ON DELETE SET NULL;
-- modify "alert_definitions" table
ALTER TABLE "alert_definitions" ADD CONSTRAINT "alert_definitions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "alert_definitions_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL;
-- modify "alert_episodes" table
ALTER TABLE "alert_episodes" ADD CONSTRAINT "alert_episodes_alert_definitions_episodes" FOREIGN KEY ("alert_definition_id") REFERENCES "alert_definitions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "alert_episodes_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "alert_episodes_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "alert_episodes_environment_segments_environment_segment" FOREIGN KEY ("environment_segment_id") REFERENCES "environment_segments" ("id") ON DELETE NO ACTION;
-- modify "alert_feedbacks" table
ALTER TABLE "alert_feedbacks" ADD CONSTRAINT "alert_feedbacks_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "alert_feedbacks_alert_instances_alert_instance" FOREIGN KEY ("alert_instance_id") REFERENCES "alert_instances" ("id") ON DELETE NO ACTION;
-- modify "alert_instances" table
ALTER TABLE "alert_instances" ADD CONSTRAINT "alert_instances_alert_episodes_instances" FOREIGN KEY ("alert_episode_id") REFERENCES "alert_episodes" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "alert_instances_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "alert_instance_events" table
ALTER TABLE "alert_instance_events" ADD CONSTRAINT "alert_instance_events_alert_instances_events" FOREIGN KEY ("alert_instance_id") REFERENCES "alert_instances" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "alert_instance_events_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "alert_instance_events_normalized_events_event" FOREIGN KEY ("event_id") REFERENCES "normalized_events" ("id") ON DELETE NO ACTION;
-- modify "auto_watch_definitions" table
ALTER TABLE "auto_watch_definitions" ADD CONSTRAINT "auto_watch_definitions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "auto_watch_definitions_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "auto_watch_definitions_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "change_links" table
ALTER TABLE "change_links" ADD CONSTRAINT "change_links_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_links_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_links_change_proposals_change_proposal" FOREIGN KEY ("change_proposal_id") REFERENCES "change_proposals" ("id") ON DELETE CASCADE;
-- modify "change_points" table
ALTER TABLE "change_points" ADD CONSTRAINT "change_points_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_points_normalized_events_latest_event" FOREIGN KEY ("latest_event_id") REFERENCES "normalized_events" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_points_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "change_points_environment_segments_environment_segment" FOREIGN KEY ("environment_segment_id") REFERENCES "environment_segments" ("id") ON DELETE NO ACTION;
-- modify "change_point_involvements" table
ALTER TABLE "change_point_involvements" ADD CONSTRAINT "change_point_involvements_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_point_involvements_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_point_involvements_knowledge_subject_alias_subject_alias" FOREIGN KEY ("subject_alias_id") REFERENCES "knowledge_subject_alias" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "change_point_involvements_knowledge_evidences_evidence" FOREIGN KEY ("evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE CASCADE;
-- modify "change_proposals" table
ALTER TABLE "change_proposals" ADD CONSTRAINT "change_proposals_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_proposals_normalized_events_latest_event" FOREIGN KEY ("latest_event_id") REFERENCES "normalized_events" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_proposals_knowledge_entities_repo_entity" FOREIGN KEY ("repo_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "change_proposal_revisions" table
ALTER TABLE "change_proposal_revisions" ADD CONSTRAINT "change_proposal_revisions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_proposal_revisions_change_proposals_change_proposal" FOREIGN KEY ("change_proposal_id") REFERENCES "change_proposals" ("id") ON DELETE CASCADE, ADD CONSTRAINT "change_proposal_revisions_know_045d66d5a060c997a7cf0f93ba65d5bb" FOREIGN KEY ("repository_evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE CASCADE;
-- modify "deployment_change_details" table
ALTER TABLE "deployment_change_details" ADD CONSTRAINT "deployment_change_details_change_points_deployment_details" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE, ADD CONSTRAINT "deployment_change_details_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "deployment_change_details_knowledge_entities_repo_entity" FOREIGN KEY ("repo_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "deployment_change_details_change_points_reverts_change_point" FOREIGN KEY ("reverts_change_point_id") REFERENCES "change_points" ("id") ON DELETE SET NULL;
-- modify "discussion_comments" table
ALTER TABLE "discussion_comments" ADD CONSTRAINT "discussion_comments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "discussion_comments_discussion_threads_thread" FOREIGN KEY ("thread_id") REFERENCES "discussion_threads" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "discussion_comments_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "discussion_threads" table
ALTER TABLE "discussion_threads" ADD CONSTRAINT "discussion_threads_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "discussion_threads_system_analyses_analysis" FOREIGN KEY ("analysis_id") REFERENCES "system_analyses" ("id") ON DELETE SET NULL, ADD CONSTRAINT "discussion_threads_retrospectives_retrospective" FOREIGN KEY ("retrospective_id") REFERENCES "retrospectives" ("id") ON DELETE SET NULL, ADD CONSTRAINT "discussion_threads_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "discussion_threads_users_resolved_by" FOREIGN KEY ("resolved_by_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "discussion_threads_investigation_findings_target_finding" FOREIGN KEY ("target_finding_id") REFERENCES "investigation_findings" ("id") ON DELETE SET NULL, ADD CONSTRAINT "discussion_threads_system_analysis_entries_target_entry" FOREIGN KEY ("target_entry_id") REFERENCES "system_analysis_entries" ("id") ON DELETE SET NULL, ADD CONSTRAINT "discussion_threads_normalized_events_target_normalized_event" FOREIGN KEY ("target_normalized_event_id") REFERENCES "normalized_events" ("id") ON DELETE SET NULL, ADD CONSTRAINT "discussion_threads_knowledge_entities_target_knowledge_entity" FOREIGN KEY ("target_knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "discussion_threads_knowledge_r_ffaf506c4baef0b857b7dfa76ee423ab" FOREIGN KEY ("target_knowledge_relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE NO ACTION;
-- modify "documents" table
ALTER TABLE "documents" ADD CONSTRAINT "documents_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "document_accesses" table
ALTER TABLE "document_accesses" ADD CONSTRAINT "document_accesses_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "document_accesses_documents_document" FOREIGN KEY ("document_id") REFERENCES "documents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "document_accesses_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "document_accesses_teams_team" FOREIGN KEY ("team_id") REFERENCES "teams" ("id") ON DELETE SET NULL;
-- modify "entity_health_assessments" table
ALTER TABLE "entity_health_assessments" ADD CONSTRAINT "entity_health_assessments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "entity_health_assessments_entity_health_profiles_profile" FOREIGN KEY ("profile_id") REFERENCES "entity_health_profiles" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_assessments_entity_health_checks_check" FOREIGN KEY ("check_id") REFERENCES "entity_health_checks" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_assessments_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_assessments_envi_66a020a78aacfd1a37beac6774a4f3a4" FOREIGN KEY ("environment_segment_id") REFERENCES "environment_segments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_assessments_provider_reads_provider_read" FOREIGN KEY ("provider_read_id") REFERENCES "provider_reads" ("id") ON DELETE NO ACTION;
-- modify "entity_health_checks" table
ALTER TABLE "entity_health_checks" ADD CONSTRAINT "entity_health_checks_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "entity_health_checks_entity_health_profiles_profile" FOREIGN KEY ("profile_id") REFERENCES "entity_health_profiles" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_checks_environment_segments_environment_segment" FOREIGN KEY ("environment_segment_id") REFERENCES "environment_segments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_checks_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE SET NULL;
-- modify "entity_health_profiles" table
ALTER TABLE "entity_health_profiles" ADD CONSTRAINT "entity_health_profiles_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "entity_health_profiles_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "entity_health_profiles_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION;
-- modify "environments" table
ALTER TABLE "environments" ADD CONSTRAINT "environments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "environment_alias" table
ALTER TABLE "environment_alias" ADD CONSTRAINT "environment_alias_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "environment_alias_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE CASCADE, ADD CONSTRAINT "environment_alias_environment_segments_segment" FOREIGN KEY ("environment_segment_id") REFERENCES "environment_segments" ("id") ON DELETE CASCADE;
-- modify "environment_segments" table
ALTER TABLE "environment_segments" ADD CONSTRAINT "environment_segments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "environment_segments_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION;
-- modify "event_annotations" table
ALTER TABLE "event_annotations" ADD CONSTRAINT "event_annotations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "event_annotations_normalized_events_event" FOREIGN KEY ("event_id") REFERENCES "normalized_events" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "event_annotations_users_creator" FOREIGN KEY ("creator_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "human_reports" table
ALTER TABLE "human_reports" ADD CONSTRAINT "human_reports_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "human_reports_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "human_reports_knowledge_entities_service_entity" FOREIGN KEY ("service_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "human_reports_users_reported_by_user" FOREIGN KEY ("reported_by_user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "incidents" table
ALTER TABLE "incidents" ADD CONSTRAINT "incidents_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incidents_incident_severities_severity" FOREIGN KEY ("severity_id") REFERENCES "incident_severities" ("id") ON DELETE SET NULL, ADD CONSTRAINT "incidents_incident_types_type" FOREIGN KEY ("type_id") REFERENCES "incident_types" ("id") ON DELETE SET NULL, ADD CONSTRAINT "incidents_users_declared_by" FOREIGN KEY ("declared_by_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "incidents_system_analyses_incident" FOREIGN KEY ("system_analysis_id") REFERENCES "system_analyses" ("id") ON DELETE NO ACTION;
-- modify "incident_changes" table
ALTER TABLE "incident_changes" ADD CONSTRAINT "incident_changes_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_changes_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_changes_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_changes_change_proposals_change_proposal" FOREIGN KEY ("change_proposal_id") REFERENCES "change_proposals" ("id") ON DELETE CASCADE;
-- modify "incident_debriefs" table
ALTER TABLE "incident_debriefs" ADD CONSTRAINT "incident_debriefs_incidents_debriefs" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_debriefs_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debriefs_users_incident_debriefs" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "incident_debrief_messages" table
ALTER TABLE "incident_debrief_messages" ADD CONSTRAINT "incident_debrief_messages_incident_debriefs_messages" FOREIGN KEY ("debrief_id") REFERENCES "incident_debriefs" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_debrief_messages_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_messages_inci_0d1f0b105ef851edb04b442b34a0d17f" FOREIGN KEY ("question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE SET NULL;
-- modify "incident_debrief_questions" table
ALTER TABLE "incident_debrief_questions" ADD CONSTRAINT "incident_debrief_questions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_suggestions" table
ALTER TABLE "incident_debrief_suggestions" ADD CONSTRAINT "incident_debrief_suggestions_incident_debriefs_suggestions" FOREIGN KEY ("incident_debrief_suggestions") REFERENCES "incident_debriefs" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_debrief_suggestions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_fields" table
ALTER TABLE "incident_fields" ADD CONSTRAINT "incident_fields_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_field_options" table
ALTER TABLE "incident_field_options" ADD CONSTRAINT "incident_field_options_incident_fields_options" FOREIGN KEY ("incident_field_id") REFERENCES "incident_fields" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_field_options_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_impacts" table
ALTER TABLE "incident_impacts" ADD CONSTRAINT "incident_impacts_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_impacts_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_impacts_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "incident_links" table
ALTER TABLE "incident_links" ADD CONSTRAINT "incident_links_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_links_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_links_incidents_linked_incident" FOREIGN KEY ("linked_incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION;
-- modify "incident_milestones" table
ALTER TABLE "incident_milestones" ADD CONSTRAINT "incident_milestones_incidents_milestones" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_milestones_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_milestones_users_incident_milestones" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "incident_roles" table
ALTER TABLE "incident_roles" ADD CONSTRAINT "incident_roles_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_role_assignments" table
ALTER TABLE "incident_role_assignments" ADD CONSTRAINT "incident_role_assignments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_role_assignments_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_role_assignments_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "incident_role_assignments_incident_roles_role" FOREIGN KEY ("role_id") REFERENCES "incident_roles" ("id") ON DELETE NO ACTION;
-- modify "incident_severities" table
ALTER TABLE "incident_severities" ADD CONSTRAINT "incident_severities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_tags" table
ALTER TABLE "incident_tags" ADD CONSTRAINT "incident_tags_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_types" table
ALTER TABLE "incident_types" ADD CONSTRAINT "incident_types_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "integrations" table
ALTER TABLE "integrations" ADD CONSTRAINT "integrations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "integrations_environments_default_environment" FOREIGN KEY ("default_environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION;
-- modify "integration_activities" table
ALTER TABLE "integration_activities" ADD CONSTRAINT "integration_activities_integrations_activity" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "integration_activities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "integration_event_sync_cursors" table
ALTER TABLE "integration_event_sync_cursors" ADD CONSTRAINT "integration_event_sync_cursors_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "integration_event_sync_cursors_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE CASCADE;
-- modify "integration_event_sync_runs" table
ALTER TABLE "integration_event_sync_runs" ADD CONSTRAINT "integration_event_sync_runs_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "integration_event_sync_runs_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE CASCADE;
-- modify "integration_user_install_states" table
ALTER TABLE "integration_user_install_states" ADD CONSTRAINT "integration_user_install_states_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "integration_user_install_states_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "investigations" table
ALTER TABLE "investigations" ADD CONSTRAINT "investigations_agent_sessions_investigation" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigations_system_analyses_investigation" FOREIGN KEY ("system_analysis_id") REFERENCES "system_analyses" ("id") ON DELETE NO ACTION;
-- modify "investigation_evidence_revisions" table
ALTER TABLE "investigation_evidence_revisions" ADD CONSTRAINT "investigation_evidence_revisio_80602e4f97e659a214870e7c49c36239" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigation_evidence_revisions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_evidence_revisions_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE RESTRICT;
-- modify "investigation_findings" table
ALTER TABLE "investigation_findings" ADD CONSTRAINT "investigation_findings_investigations_findings" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_findings_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_findings_investigation_user_inputs_user_input" FOREIGN KEY ("user_input_id") REFERENCES "investigation_user_inputs" ("id") ON DELETE NO ACTION;
-- modify "investigation_finding_versions" table
ALTER TABLE "investigation_finding_versions" ADD CONSTRAINT "investigation_finding_versions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_finding_versions_investigation_findings_finding" FOREIGN KEY ("finding_id") REFERENCES "investigation_findings" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_finding_versions_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION;
-- modify "investigation_finding_version_links" table
ALTER TABLE "investigation_finding_version_links" ADD CONSTRAINT "investigation_finding_version_links_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_finding_version__a858640a5bb4fc046ffa66f7471569d0" FOREIGN KEY ("source_version_id") REFERENCES "investigation_finding_versions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_finding_version__c6b71b5605fe6436c7e142fff566eb32" FOREIGN KEY ("target_version_id") REFERENCES "investigation_finding_versions" ("id") ON DELETE NO ACTION;
-- modify "investigation_hypotheses" table
ALTER TABLE "investigation_hypotheses" ADD CONSTRAINT "investigation_hypotheses_investigations_hypotheses" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_hypotheses_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "investigation_hypothesis_versions" table
ALTER TABLE "investigation_hypothesis_versions" ADD CONSTRAINT "investigation_hypothesis_versions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_hypothesis_versi_8a313c9666ec14f3a56be08b9114c170" FOREIGN KEY ("hypothesis_id") REFERENCES "investigation_hypotheses" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_hypothesis_versions_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION;
-- modify "investigation_output_references" table
ALTER TABLE "investigation_output_references" ADD CONSTRAINT "investigation_output_references_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_output_references_investigation_reports_report" FOREIGN KEY ("report_id") REFERENCES "investigation_reports" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_output_reference_694e046dee9043d3d8ab666387b3b77b" FOREIGN KEY ("finding_version_id") REFERENCES "investigation_finding_versions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_output_reference_301855c5320da85fac0a55377fdf5c0d" FOREIGN KEY ("hypothesis_version_id") REFERENCES "investigation_hypothesis_versions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_output_reference_19d5676cbf4c7efbfe0274329fc6dce2" FOREIGN KEY ("knowledge_evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigation_output_references_provider_reads_provider_read" FOREIGN KEY ("provider_read_id") REFERENCES "provider_reads" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigation_output_reference_fd772e5a374224daf59f09149434bd48" FOREIGN KEY ("operational_learning_id") REFERENCES "operational_learnings" ("id") ON DELETE NO ACTION;
-- modify "investigation_publication_intents" table
ALTER TABLE "investigation_publication_intents" ADD CONSTRAINT "investigation_publication_inte_c881e649736dede4352305d50f051306" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_publication_intents_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_publication_intents_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION;
-- modify "investigation_reports" table
ALTER TABLE "investigation_reports" ADD CONSTRAINT "investigation_reports_investigations_reports" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_reports_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_reports_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION;
-- modify "investigation_user_inputs" table
ALTER TABLE "investigation_user_inputs" ADD CONSTRAINT "investigation_user_inputs_investigations_user_inputs" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigation_user_inputs_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "investigation_user_inputs_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "investigation_user_inputs_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE RESTRICT;
-- modify "knowledge_entities" table
ALTER TABLE "knowledge_entities" ADD CONSTRAINT "knowledge_entities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "knowledge_entity_linking_attributes" table
ALTER TABLE "knowledge_entity_linking_attributes" ADD CONSTRAINT "knowledge_entity_linking_attributes_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_entity_linking_attributes_knowledge_entities_entity" FOREIGN KEY ("entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE CASCADE;
-- modify "knowledge_evidences" table
ALTER TABLE "knowledge_evidences" ADD CONSTRAINT "knowledge_evidences_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_evidences_normalized_events_event" FOREIGN KEY ("event_id") REFERENCES "normalized_events" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "knowledge_evidences_knowledge_subject_alias_subject_alias" FOREIGN KEY ("subject_alias_id") REFERENCES "knowledge_subject_alias" ("id") ON DELETE NO ACTION;
-- modify "knowledge_proposals" table
ALTER TABLE "knowledge_proposals" ADD CONSTRAINT "knowledge_proposals_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_proposals_knowledge_evidences_evidence" FOREIGN KEY ("evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE NO ACTION;
-- modify "knowledge_proposal_decisions" table
ALTER TABLE "knowledge_proposal_decisions" ADD CONSTRAINT "knowledge_proposal_decisions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_proposal_decisions_knowledge_proposals_proposal" FOREIGN KEY ("proposal_id") REFERENCES "knowledge_proposals" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "knowledge_proposal_decisions_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "knowledge_proposal_decisions_k_7c7504d2f9caa6c1d7271731ce6ddbdb" FOREIGN KEY ("implied_by_proposal_id") REFERENCES "knowledge_proposals" ("id") ON DELETE SET NULL;
-- modify "knowledge_relationships" table
ALTER TABLE "knowledge_relationships" ADD CONSTRAINT "knowledge_relationships_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_relationships_knowledge_entities_source_entity" FOREIGN KEY ("source_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "knowledge_relationships_knowledge_entities_target_entity" FOREIGN KEY ("target_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "knowledge_subject_alias" table
ALTER TABLE "knowledge_subject_alias" ADD CONSTRAINT "knowledge_subject_alias_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_subject_alias_knowledge_entities_entity" FOREIGN KEY ("entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_subject_alias_knowledge_relationships_relationship" FOREIGN KEY ("relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE CASCADE, ADD CONSTRAINT "knowledge_subject_alias_knowledge_proposals_merged_by_proposal" FOREIGN KEY ("merged_by_proposal_id") REFERENCES "knowledge_proposals" ("id") ON DELETE SET NULL;
-- modify "learning_contradictions" table
ALTER TABLE "learning_contradictions" ADD CONSTRAINT "learning_contradictions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "learning_contradictions_operational_learnings_learning" FOREIGN KEY ("operational_learning_id") REFERENCES "operational_learnings" ("id") ON DELETE CASCADE, ADD CONSTRAINT "learning_contradictions_learning_extraction_runs_extraction_run" FOREIGN KEY ("extraction_run_id") REFERENCES "learning_extraction_runs" ("id") ON DELETE CASCADE;
-- modify "learning_extraction_runs" table
ALTER TABLE "learning_extraction_runs" ADD CONSTRAINT "learning_extraction_runs_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "learning_extraction_runs_agent_turns_agent_turn" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE SET NULL;
-- modify "meeting_schedules" table
ALTER TABLE "meeting_schedules" ADD CONSTRAINT "meeting_schedules_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "meeting_sessions" table
ALTER TABLE "meeting_sessions" ADD CONSTRAINT "meeting_sessions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "meeting_sessions_meeting_schedules_schedule" FOREIGN KEY ("meeting_session_schedule") REFERENCES "meeting_schedules" ("id") ON DELETE SET NULL;
-- modify "normalized_events" table
ALTER TABLE "normalized_events" ADD CONSTRAINT "normalized_events_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "normalized_events_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE SET NULL;
-- modify "normalized_event_projections" table
ALTER TABLE "normalized_event_projections" ADD CONSTRAINT "normalized_event_projections_normalized_events_projection" FOREIGN KEY ("event_id") REFERENCES "normalized_events" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "normalized_event_projections_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "normalized_event_projection_entities" table
ALTER TABLE "normalized_event_projection_entities" ADD CONSTRAINT "normalized_event_projection_entities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "normalized_event_projection_en_d9d2365014bd43baede970b5b24d3664" FOREIGN KEY ("projection_id") REFERENCES "normalized_event_projections" ("id") ON DELETE NO ACTION;
-- modify "observation_scopes" table
ALTER TABLE "observation_scopes" ADD CONSTRAINT "observation_scopes_alert_episodes_observation_scope" FOREIGN KEY ("alert_episode_id") REFERENCES "alert_episodes" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_scopes_human_reports_observation_scope" FOREIGN KEY ("human_report_id") REFERENCES "human_reports" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_scopes_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_scopes_watch_findings_observation_scope" FOREIGN KEY ("watch_finding_id") REFERENCES "watch_findings" ("id") ON DELETE CASCADE;
-- modify "observation_scope_entities" table
ALTER TABLE "observation_scope_entities" ADD CONSTRAINT "observation_scope_entities_observation_scopes_entities" FOREIGN KEY ("scope_id") REFERENCES "observation_scopes" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_scope_entities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_scope_entities_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "observation_sources" table
ALTER TABLE "observation_sources" ADD CONSTRAINT "observation_sources_alert_definitions_observation_source" FOREIGN KEY ("alert_definition_id") REFERENCES "alert_definitions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_sources_auto_watch_definitions_observation_source" FOREIGN KEY ("auto_watch_definition_id") REFERENCES "auto_watch_definitions" ("id") ON DELETE SET NULL, ADD CONSTRAINT "observation_sources_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "observation_sources_users_attention_set_by_user" FOREIGN KEY ("attention_set_by_user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "oncall_handover_templates" table
ALTER TABLE "oncall_handover_templates" ADD CONSTRAINT "oncall_handover_templates_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "oncall_rosters" table
ALTER TABLE "oncall_rosters" ADD CONSTRAINT "oncall_rosters_oncall_handover_templates_roster" FOREIGN KEY ("handover_template_id") REFERENCES "oncall_handover_templates" ("id") ON DELETE SET NULL, ADD CONSTRAINT "oncall_rosters_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "oncall_roster_metrics" table
ALTER TABLE "oncall_roster_metrics" ADD CONSTRAINT "oncall_roster_metrics_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "oncall_roster_metrics_oncall_rosters_roster" FOREIGN KEY ("roster_id") REFERENCES "oncall_rosters" ("id") ON DELETE NO ACTION;
-- modify "oncall_schedules" table
ALTER TABLE "oncall_schedules" ADD CONSTRAINT "oncall_schedules_oncall_rosters_schedules" FOREIGN KEY ("roster_id") REFERENCES "oncall_rosters" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "oncall_schedules_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "oncall_schedule_participants" table
ALTER TABLE "oncall_schedule_participants" ADD CONSTRAINT "oncall_schedule_participants_oncall_schedules_participants" FOREIGN KEY ("schedule_id") REFERENCES "oncall_schedules" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "oncall_schedule_participants_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "oncall_schedule_participants_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "oncall_shifts" table
ALTER TABLE "oncall_shifts" ADD CONSTRAINT "oncall_shifts_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "oncall_shifts_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "oncall_shifts_oncall_rosters_roster" FOREIGN KEY ("roster_id") REFERENCES "oncall_rosters" ("id") ON DELETE NO ACTION;
-- modify "oncall_shift_handovers" table
ALTER TABLE "oncall_shift_handovers" ADD CONSTRAINT "oncall_shift_handovers_oncall_shifts_handover" FOREIGN KEY ("shift_id") REFERENCES "oncall_shifts" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "oncall_shift_handovers_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "oncall_shift_metrics" table
ALTER TABLE "oncall_shift_metrics" ADD CONSTRAINT "oncall_shift_metrics_oncall_shifts_metrics" FOREIGN KEY ("shift_id") REFERENCES "oncall_shifts" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "oncall_shift_metrics_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "operational_learnings" table
ALTER TABLE "operational_learnings" ADD CONSTRAINT "operational_learnings_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "operational_learnings_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learnings_playbooks_playbook" FOREIGN KEY ("playbook_id") REFERENCES "playbooks" ("id") ON DELETE SET NULL, ADD CONSTRAINT "operational_learnings_users_author" FOREIGN KEY ("author_user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learnings_users_retired_by" FOREIGN KEY ("retired_by_user_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "operational_learnings_users_confirmed_by" FOREIGN KEY ("confirmed_by_user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "operational_learning_evidences" table
ALTER TABLE "operational_learning_evidences" ADD CONSTRAINT "operational_learning_evidences_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "operational_learning_evidences_operational_learnings_learning" FOREIGN KEY ("learning_id") REFERENCES "operational_learnings" ("id") ON DELETE CASCADE, ADD CONSTRAINT "operational_learning_evidences_provider_reads_provider_read" FOREIGN KEY ("provider_read_id") REFERENCES "provider_reads" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_ae63c71eda7b94c8898d2be9e227f28a" FOREIGN KEY ("knowledge_evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_watches_watch" FOREIGN KEY ("watch_id") REFERENCES "watches" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_evidences_66c2219b7c66c08142c853b985ecef13" FOREIGN KEY ("normalized_event_id") REFERENCES "normalized_events" ("id") ON DELETE NO ACTION;
-- modify "operational_learning_subjects" table
ALTER TABLE "operational_learning_subjects" ADD CONSTRAINT "operational_learning_subjects_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "operational_learning_subjects_operational_learnings_learning" FOREIGN KEY ("learning_id") REFERENCES "operational_learnings" ("id") ON DELETE CASCADE, ADD CONSTRAINT "operational_learning_subjects__9e06b13af42f3e1f2fac485acbb66622" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "operational_learning_subjects__ee2d78ddbd30c203b91a60eb30990f5a" FOREIGN KEY ("knowledge_relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE NO ACTION;
-- modify "organizations" table
ALTER TABLE "organizations" ADD CONSTRAINT "organizations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "organization_preferences" table
ALTER TABLE "organization_preferences" ADD CONSTRAINT "organization_preferences_organizations_preferences" FOREIGN KEY ("organization_id") REFERENCES "organizations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "organization_preferences_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "outcome_verifications" table
ALTER TABLE "outcome_verifications" ADD CONSTRAINT "outcome_verifications_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "outcome_verifications_watches_watch" FOREIGN KEY ("watch_id") REFERENCES "watches" ("id") ON DELETE CASCADE, ADD CONSTRAINT "outcome_verifications_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE CASCADE;
-- modify "playbooks" table
ALTER TABLE "playbooks" ADD CONSTRAINT "playbooks_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "provider_reads" table
ALTER TABLE "provider_reads" ADD CONSTRAINT "provider_reads_agent_turns_provider_reads" FOREIGN KEY ("agent_turn_id") REFERENCES "agent_turns" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "provider_reads_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "provider_reads_agent_sessions_agent_session" FOREIGN KEY ("agent_session_id") REFERENCES "agent_sessions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "provider_reads_knowledge_entities_subject_entity" FOREIGN KEY ("subject_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "provider_reads_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE SET NULL;
-- modify "retrospectives" table
ALTER TABLE "retrospectives" ADD CONSTRAINT "retrospectives_documents_retrospective" FOREIGN KEY ("document_id") REFERENCES "documents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "retrospectives_incidents_retrospective" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "retrospectives_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "retrospectives_users_owner" FOREIGN KEY ("owner_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "retrospectives_users_closed_by" FOREIGN KEY ("closed_by_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "reviews" table
ALTER TABLE "reviews" ADD CONSTRAINT "reviews_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "reviews_retrospectives_retrospective" FOREIGN KEY ("retrospective_id") REFERENCES "retrospectives" ("id") ON DELETE SET NULL, ADD CONSTRAINT "reviews_system_analysis_entries_analysis_entry" FOREIGN KEY ("analysis_entry_id") REFERENCES "system_analysis_entries" ("id") ON DELETE SET NULL, ADD CONSTRAINT "reviews_discussion_comments_comment" FOREIGN KEY ("comment_id") REFERENCES "discussion_comments" ("id") ON DELETE SET NULL, ADD CONSTRAINT "reviews_users_requester" FOREIGN KEY ("requester_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "reviews_users_reviewer" FOREIGN KEY ("reviewer_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "review_items" table
ALTER TABLE "review_items" ADD CONSTRAINT "review_items_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "review_items_operational_learnings_learning" FOREIGN KEY ("operational_learning_id") REFERENCES "operational_learnings" ("id") ON DELETE CASCADE, ADD CONSTRAINT "review_items_users_flagged_by" FOREIGN KEY ("flagged_by_user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "review_items_users_resolved_by" FOREIGN KEY ("resolved_by_user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "sequence_counters" table
ALTER TABLE "sequence_counters" ADD CONSTRAINT "sequence_counters_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "situations" table
ALTER TABLE "situations" ADD CONSTRAINT "situations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situations_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "situations_investigations_investigation" FOREIGN KEY ("investigation_id") REFERENCES "investigations" ("id") ON DELETE SET NULL, ADD CONSTRAINT "situations_incidents_declared_incident" FOREIGN KEY ("declared_incident_id") REFERENCES "incidents" ("id") ON DELETE SET NULL, ADD CONSTRAINT "situations_system_analyses_situation" FOREIGN KEY ("system_analysis_id") REFERENCES "system_analyses" ("id") ON DELETE SET NULL;
-- modify "situation_actions" table
ALTER TABLE "situation_actions" ADD CONSTRAINT "situation_actions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_actions_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "situation_actions_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "situation_judgments" table
ALTER TABLE "situation_judgments" ADD CONSTRAINT "situation_judgments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_judgments_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE NO ACTION;
-- modify "situation_notices" table
ALTER TABLE "situation_notices" ADD CONSTRAINT "situation_notices_situations_notices" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_notices_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_notices_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE CASCADE;
-- modify "situation_observations" table
ALTER TABLE "situation_observations" ADD CONSTRAINT "situation_observations_alert_episodes_situation_observations" FOREIGN KEY ("alert_episode_id") REFERENCES "alert_episodes" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_observations_human_reports_situation_observations" FOREIGN KEY ("human_report_id") REFERENCES "human_reports" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_observations_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_observations_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "situation_observations_situati_fbde1b1cd106e65a22d7be74283bebfc" FOREIGN KEY ("observation_group_id") REFERENCES "situation_observation_groups" ("id") ON DELETE SET NULL, ADD CONSTRAINT "situation_observations_observation_sources_observation_source" FOREIGN KEY ("observation_source_id") REFERENCES "observation_sources" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "situation_observations_watch_findings_situation_observations" FOREIGN KEY ("watch_finding_id") REFERENCES "watch_findings" ("id") ON DELETE CASCADE;
-- modify "situation_observation_groups" table
ALTER TABLE "situation_observation_groups" ADD CONSTRAINT "situation_observation_groups_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "situation_observation_groups_situations_situation" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE NO ACTION;
-- modify "system_analyses" table
ALTER TABLE "system_analyses" ADD CONSTRAINT "system_analyses_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analyses_knowledge_entities_scope_entity" FOREIGN KEY ("scope_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL, ADD CONSTRAINT "system_analyses_knowledge_entities_subject_entity" FOREIGN KEY ("subject_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL;
-- modify "system_analysis_entities" table
ALTER TABLE "system_analysis_entities" ADD CONSTRAINT "system_analysis_entities_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analysis_entities_system_analyses_analysis" FOREIGN KEY ("analysis_id") REFERENCES "system_analyses" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "system_analysis_entities_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "system_analysis_entries" table
ALTER TABLE "system_analysis_entries" ADD CONSTRAINT "system_analysis_entries_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analysis_entries_system_analyses_analysis" FOREIGN KEY ("analysis_id") REFERENCES "system_analyses" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "system_analysis_entries_users_author" FOREIGN KEY ("author_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "system_analysis_entries_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE;
-- modify "system_analysis_entry_subjects" table
ALTER TABLE "system_analysis_entry_subjects" ADD CONSTRAINT "system_analysis_entry_subjects_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analysis_entry_subjects_system_analysis_entries_entry" FOREIGN KEY ("entry_id") REFERENCES "system_analysis_entries" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analysis_entry_subjects_49d5b666fad2cccccfff680228c04fc3" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL, ADD CONSTRAINT "system_analysis_entry_subjects_900e59485c580b401fec755bd8cd2504" FOREIGN KEY ("knowledge_relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE SET NULL, ADD CONSTRAINT "system_analysis_entry_subjects_1264d7dddb02bff88a4448e8cddecac8" FOREIGN KEY ("knowledge_evidence_id") REFERENCES "knowledge_evidences" ("id") ON DELETE SET NULL;
-- modify "system_analysis_relationships" table
ALTER TABLE "system_analysis_relationships" ADD CONSTRAINT "system_analysis_relationships_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_analysis_relationships_system_analyses_analysis" FOREIGN KEY ("analysis_id") REFERENCES "system_analyses" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "system_analysis_relationships__b7ca708fb4a6c01cc857332c522e01e3" FOREIGN KEY ("knowledge_relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE NO ACTION;
-- modify "system_hazards" table
ALTER TABLE "system_hazards" ADD CONSTRAINT "system_hazards_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "system_hazards_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL;
-- modify "system_hazard_risk_assessments" table
ALTER TABLE "system_hazard_risk_assessments" ADD CONSTRAINT "system_hazard_risk_assessments_system_hazards_risk_assessments" FOREIGN KEY ("system_hazard_id") REFERENCES "system_hazards" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "system_hazard_risk_assessments_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "tasks" table
ALTER TABLE "tasks" ADD CONSTRAINT "tasks_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "tasks_system_analysis_entries_origin_entry" FOREIGN KEY ("origin_entry_id") REFERENCES "system_analysis_entries" ("id") ON DELETE SET NULL, ADD CONSTRAINT "tasks_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE SET NULL, ADD CONSTRAINT "tasks_users_assignee" FOREIGN KEY ("assignee_id") REFERENCES "users" ("id") ON DELETE SET NULL, ADD CONSTRAINT "tasks_users_creator" FOREIGN KEY ("creator_id") REFERENCES "users" ("id") ON DELETE SET NULL;
-- modify "teams" table
ALTER TABLE "teams" ADD CONSTRAINT "teams_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "teams_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL;
-- modify "team_memberships" table
ALTER TABLE "team_memberships" ADD CONSTRAINT "team_memberships_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "team_memberships_knowledge_relationships_knowledge_relationship" FOREIGN KEY ("knowledge_relationship_id") REFERENCES "knowledge_relationships" ("id") ON DELETE SET NULL, ADD CONSTRAINT "team_memberships_teams_team" FOREIGN KEY ("team_id") REFERENCES "teams" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "team_memberships_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION;
-- modify "tickets" table
ALTER TABLE "tickets" ADD CONSTRAINT "tickets_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "unresolved_environment_alias" table
ALTER TABLE "unresolved_environment_alias" ADD CONSTRAINT "unresolved_environment_alias_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "unresolved_environment_alias_integrations_integration" FOREIGN KEY ("integration_id") REFERENCES "integrations" ("id") ON DELETE CASCADE, ADD CONSTRAINT "unresolved_environment_alias_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE CASCADE;
-- modify "users" table
ALTER TABLE "users" ADD CONSTRAINT "users_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "users_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE SET NULL;
-- modify "user_auth_sessions" table
ALTER TABLE "user_auth_sessions" ADD CONSTRAINT "user_auth_sessions_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "user_auth_sessions_users_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "user_auth_sessions_organizations_organization" FOREIGN KEY ("organization_id") REFERENCES "organizations" ("id") ON DELETE NO ACTION;
-- modify "user_preferences" table
ALTER TABLE "user_preferences" ADD CONSTRAINT "user_preferences_users_preferences" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "user_preferences_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "video_conferences" table
ALTER TABLE "video_conferences" ADD CONSTRAINT "video_conferences_meeting_sessions_video_conference" FOREIGN KEY ("meeting_session_id") REFERENCES "meeting_sessions" ("id") ON DELETE SET NULL, ADD CONSTRAINT "video_conferences_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "video_conferences_incidents_incident" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE SET NULL;
-- modify "watches" table
ALTER TABLE "watches" ADD CONSTRAINT "watches_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "watches_change_points_change_point" FOREIGN KEY ("change_point_id") REFERENCES "change_points" ("id") ON DELETE CASCADE, ADD CONSTRAINT "watches_auto_watch_definitions_auto_watch_definition" FOREIGN KEY ("auto_watch_definition_id") REFERENCES "auto_watch_definitions" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "watches_environments_environment" FOREIGN KEY ("environment_id") REFERENCES "environments" ("id") ON DELETE NO ACTION, ADD CONSTRAINT "watches_knowledge_entities_knowledge_entity" FOREIGN KEY ("knowledge_entity_id") REFERENCES "knowledge_entities" ("id") ON DELETE NO ACTION;
-- modify "watch_check_results" table
ALTER TABLE "watch_check_results" ADD CONSTRAINT "watch_check_results_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE, ADD CONSTRAINT "watch_check_results_watches_watch" FOREIGN KEY ("watch_id") REFERENCES "watches" ("id") ON DELETE CASCADE, ADD CONSTRAINT "watch_check_results_provider_reads_provider_read" FOREIGN KEY ("provider_read_id") REFERENCES "provider_reads" ("id") ON DELETE NO ACTION;
-- modify "watch_findings" table
ALTER TABLE "watch_findings" ADD CONSTRAINT "watch_findings_watches_finding" FOREIGN KEY ("watch_id") REFERENCES "watches" ("id") ON DELETE CASCADE, ADD CONSTRAINT "watch_findings_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;
-- modify "incident_situations" table
ALTER TABLE "incident_situations" ADD CONSTRAINT "incident_situations_incident_id" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_situations_situation_id" FOREIGN KEY ("situation_id") REFERENCES "situations" ("id") ON DELETE CASCADE;
-- modify "incident_field_selections" table
ALTER TABLE "incident_field_selections" ADD CONSTRAINT "incident_field_selections_incident_id" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_field_selections_incident_field_option_id" FOREIGN KEY ("incident_field_option_id") REFERENCES "incident_field_options" ("id") ON DELETE CASCADE;
-- modify "incident_tag_assignments" table
ALTER TABLE "incident_tag_assignments" ADD CONSTRAINT "incident_tag_assignments_incident_id" FOREIGN KEY ("incident_id") REFERENCES "incidents" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_tag_assignments_incident_tag_id" FOREIGN KEY ("incident_tag_id") REFERENCES "incident_tags" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_question_incident_fields" table
ALTER TABLE "incident_debrief_question_incident_fields" ADD CONSTRAINT "incident_debrief_question_inci_44abe8f51887ab1da22a39603e050506" FOREIGN KEY ("incident_debrief_question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_question_incident_fields_incident_field_id" FOREIGN KEY ("incident_field_id") REFERENCES "incident_fields" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_question_incident_roles" table
ALTER TABLE "incident_debrief_question_incident_roles" ADD CONSTRAINT "incident_debrief_question_inci_88623030b1280506f5687158ce17d47b" FOREIGN KEY ("incident_debrief_question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_question_incident_roles_incident_role_id" FOREIGN KEY ("incident_role_id") REFERENCES "incident_roles" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_question_incident_severities" table
ALTER TABLE "incident_debrief_question_incident_severities" ADD CONSTRAINT "incident_debrief_question_inci_97954e08b0b3c4887d54c7b57902b851" FOREIGN KEY ("incident_debrief_question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_question_inci_31f81d29bd5de0dbc30bab30ee6a1ce2" FOREIGN KEY ("incident_severity_id") REFERENCES "incident_severities" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_question_incident_tags" table
ALTER TABLE "incident_debrief_question_incident_tags" ADD CONSTRAINT "incident_debrief_question_inci_5246f21c867173836779684ae23c83a5" FOREIGN KEY ("incident_debrief_question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_question_incident_tags_incident_tag_id" FOREIGN KEY ("incident_tag_id") REFERENCES "incident_tags" ("id") ON DELETE CASCADE;
-- modify "incident_debrief_question_incident_types" table
ALTER TABLE "incident_debrief_question_incident_types" ADD CONSTRAINT "incident_debrief_question_inci_4140c1ef65a5d052c29594bc82faae77" FOREIGN KEY ("incident_debrief_question_id") REFERENCES "incident_debrief_questions" ("id") ON DELETE CASCADE, ADD CONSTRAINT "incident_debrief_question_incident_types_incident_type_id" FOREIGN KEY ("incident_type_id") REFERENCES "incident_types" ("id") ON DELETE CASCADE;
-- modify "meeting_schedule_owning_team" table
ALTER TABLE "meeting_schedule_owning_team" ADD CONSTRAINT "meeting_schedule_owning_team_meeting_schedule_id" FOREIGN KEY ("meeting_schedule_id") REFERENCES "meeting_schedules" ("id") ON DELETE CASCADE, ADD CONSTRAINT "meeting_schedule_owning_team_team_id" FOREIGN KEY ("team_id") REFERENCES "teams" ("id") ON DELETE CASCADE;
-- modify "oncall_shift_handover_pinned_annotations" table
ALTER TABLE "oncall_shift_handover_pinned_annotations" ADD CONSTRAINT "oncall_shift_handover_pinned_a_ea6451c95975edb633f05ea5a22d6958" FOREIGN KEY ("oncall_shift_handover_id") REFERENCES "oncall_shift_handovers" ("id") ON DELETE CASCADE, ADD CONSTRAINT "oncall_shift_handover_pinned_annotations_event_annotation_id" FOREIGN KEY ("event_annotation_id") REFERENCES "event_annotations" ("id") ON DELETE CASCADE;
-- modify "playbook_alert_definitions" table
ALTER TABLE "playbook_alert_definitions" ADD CONSTRAINT "playbook_alert_definitions_playbook_id" FOREIGN KEY ("playbook_id") REFERENCES "playbooks" ("id") ON DELETE CASCADE, ADD CONSTRAINT "playbook_alert_definitions_alert_definition_id" FOREIGN KEY ("alert_definition_id") REFERENCES "alert_definitions" ("id") ON DELETE CASCADE;
-- modify "task_tickets" table
ALTER TABLE "task_tickets" ADD CONSTRAINT "task_tickets_task_id" FOREIGN KEY ("task_id") REFERENCES "tasks" ("id") ON DELETE CASCADE, ADD CONSTRAINT "task_tickets_ticket_id" FOREIGN KEY ("ticket_id") REFERENCES "tickets" ("id") ON DELETE CASCADE;
-- modify "team_oncall_rosters" table
ALTER TABLE "team_oncall_rosters" ADD CONSTRAINT "team_oncall_rosters_team_id" FOREIGN KEY ("team_id") REFERENCES "teams" ("id") ON DELETE CASCADE, ADD CONSTRAINT "team_oncall_rosters_oncall_roster_id" FOREIGN KEY ("oncall_roster_id") REFERENCES "oncall_rosters" ("id") ON DELETE CASCADE;
-- modify "user_watched_oncall_rosters" table
ALTER TABLE "user_watched_oncall_rosters" ADD CONSTRAINT "user_watched_oncall_rosters_user_id" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON DELETE CASCADE, ADD CONSTRAINT "user_watched_oncall_rosters_oncall_roster_id" FOREIGN KEY ("oncall_roster_id") REFERENCES "oncall_rosters" ("id") ON DELETE CASCADE;
-- modify "message_outbox" table
ALTER TABLE "message_outbox" ADD CONSTRAINT "message_outbox_tenants_tenant" FOREIGN KEY ("tenant_id") REFERENCES "tenants" ("id") ON DELETE CASCADE;

-- River 001_create_river_migration.up.sql
CREATE TABLE river.river_migration(
  id bigserial PRIMARY KEY,
  created_at timestamptz NOT NULL DEFAULT NOW(),
  version bigint NOT NULL,
  CONSTRAINT version CHECK (version >= 1)
);

CREATE UNIQUE INDEX ON river.river_migration USING btree(version);

-- River 002_initial_schema.up.sql
CREATE TYPE river.river_job_state AS ENUM(
  'available',
  'cancelled',
  'completed',
  'discarded',
  'retryable',
  'running',
  'scheduled'
);

CREATE TABLE river.river_job(
  -- 8 bytes
  id bigserial PRIMARY KEY,

  -- 8 bytes (4 bytes + 2 bytes + 2 bytes)
  --
  -- `state` is kept near the top of the table for operator convenience -- when
  -- looking at jobs with `SELECT *` it'll appear first after ID. The other two
  -- fields aren't as important but are kept adjacent to `state` for alignment
  -- to get an 8-byte block.
  state river.river_job_state NOT NULL DEFAULT 'available',
  attempt smallint NOT NULL DEFAULT 0,
  max_attempts smallint NOT NULL,

  -- 8 bytes each (no alignment needed)
  attempted_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT NOW(),
  finalized_at timestamptz,
  scheduled_at timestamptz NOT NULL DEFAULT NOW(),

  -- 2 bytes (some wasted padding probably)
  priority smallint NOT NULL DEFAULT 1,

  -- types stored out-of-band
  args jsonb,
  attempted_by text[],
  errors jsonb[],
  kind text NOT NULL,
  metadata jsonb NOT NULL DEFAULT '{}',
  queue text NOT NULL DEFAULT 'default',
  tags varchar(255)[],

  CONSTRAINT finalized_or_finalized_at_null CHECK ((state IN ('cancelled', 'completed', 'discarded') AND finalized_at IS NOT NULL) OR finalized_at IS NULL),
  CONSTRAINT max_attempts_is_positive CHECK (max_attempts > 0),
  CONSTRAINT priority_in_range CHECK (priority >= 1 AND priority <= 4),
  CONSTRAINT queue_length CHECK (char_length(queue) > 0 AND char_length(queue) < 128),
  CONSTRAINT kind_length CHECK (char_length(kind) > 0 AND char_length(kind) < 128)
);

-- We may want to consider adding another property here after `kind` if it seems
-- like it'd be useful for something.
CREATE INDEX river_job_kind ON river.river_job USING btree(kind);

CREATE INDEX river_job_state_and_finalized_at_index ON river.river_job USING btree(state, finalized_at) WHERE finalized_at IS NOT NULL;

CREATE INDEX river_job_prioritized_fetching_index ON river.river_job USING btree(state, queue, priority, scheduled_at, id);

CREATE INDEX river_job_args_index ON river.river_job USING GIN(args);

CREATE INDEX river_job_metadata_index ON river.river_job USING GIN(metadata);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION river.river_job_notify()
  RETURNS TRIGGER
  AS $$
DECLARE
  payload json;
BEGIN
  IF NEW.state = 'available' THEN
    -- Notify will coalesce duplicate notifications within a transaction, so
    -- keep these payloads generalized:
    payload = json_build_object('queue', NEW.queue);
    PERFORM
      pg_notify('river_insert', payload::text);
  END IF;
  RETURN NULL;
END;
$$
LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER river_notify
  AFTER INSERT ON river.river_job
  FOR EACH ROW
  EXECUTE PROCEDURE river.river_job_notify();

CREATE UNLOGGED TABLE river.river_leader(
    -- 8 bytes each (no alignment needed)
    elected_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,

    -- types stored out-of-band
    leader_id text NOT NULL,
    name text PRIMARY KEY,

    CONSTRAINT name_length CHECK (char_length(name) > 0 AND char_length(name) < 128),
    CONSTRAINT leader_id_length CHECK (char_length(leader_id) > 0 AND char_length(leader_id) < 128)
);


-- River 003_river_job_tags_non_null.up.sql
ALTER TABLE river.river_job ALTER COLUMN tags SET DEFAULT '{}';
UPDATE river.river_job SET tags = '{}' WHERE tags IS NULL;
ALTER TABLE river.river_job ALTER COLUMN tags SET NOT NULL;


-- River 004_pending_and_more.up.sql
-- The args column never had a NOT NULL constraint or default value at the
-- database level, though we tried to ensure one at the application level.
ALTER TABLE river.river_job ALTER COLUMN args SET DEFAULT '{}';
UPDATE river.river_job SET args = '{}' WHERE args IS NULL;
ALTER TABLE river.river_job ALTER COLUMN args SET NOT NULL;
ALTER TABLE river.river_job ALTER COLUMN args DROP DEFAULT;

-- The metadata column never had a NOT NULL constraint or default value at the
-- database level, though we tried to ensure one at the application level.
ALTER TABLE river.river_job ALTER COLUMN metadata SET DEFAULT '{}';
UPDATE river.river_job SET metadata = '{}' WHERE metadata IS NULL;
ALTER TABLE river.river_job ALTER COLUMN metadata SET NOT NULL;

-- The 'pending' job state will be used for upcoming functionality:
ALTER TYPE river.river_job_state ADD VALUE IF NOT EXISTS 'pending' AFTER 'discarded';

ALTER TABLE river.river_job DROP CONSTRAINT finalized_or_finalized_at_null;
ALTER TABLE river.river_job ADD CONSTRAINT finalized_or_finalized_at_null CHECK (
    (finalized_at IS NULL AND state NOT IN ('cancelled', 'completed', 'discarded')) OR
    (finalized_at IS NOT NULL AND state IN ('cancelled', 'completed', 'discarded'))
);

DROP TRIGGER river_notify ON river.river_job;
DROP FUNCTION river.river_job_notify;

--
-- Create table `river_queue`.
--

CREATE TABLE river.river_queue (
    name text PRIMARY KEY NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    metadata jsonb NOT NULL DEFAULT '{}' ::jsonb,
    paused_at timestamptz,
    updated_at timestamptz NOT NULL
);

--
-- Alter `river_leader` to add a default value of 'default` to `name`.
--

ALTER TABLE river.river_leader
    ALTER COLUMN name SET DEFAULT 'default',
    DROP CONSTRAINT name_length,
    ADD CONSTRAINT name_length CHECK (name = 'default');

-- River 005_migration_unique_client.up.sql
--
-- Rebuild the migration table so it's based on `(line, version)`.
--

-- +goose StatementBegin
DO
$body$
BEGIN
    -- Tolerate users who may be using their own migration system rather than
    -- River's. If they are, they will have skipped version 001 containing
    -- `CREATE TABLE river_migration`, so this table won't exist.
    IF (SELECT to_regclass('river.river_migration') IS NOT NULL) THEN
        ALTER TABLE river.river_migration
            RENAME TO river_migration_old;

        CREATE TABLE river.river_migration(
            line TEXT NOT NULL,
            version bigint NOT NULL,
            created_at timestamptz NOT NULL DEFAULT NOW(),
            CONSTRAINT line_length CHECK (char_length(line) > 0 AND char_length(line) < 128),
            CONSTRAINT version_gte_1 CHECK (version >= 1),
            PRIMARY KEY (line, version)
        );

        INSERT INTO river.river_migration
            (created_at, line, version)
        SELECT created_at, 'main', version
        FROM river.river_migration_old;

        DROP TABLE river.river_migration_old;
    END IF;
END;
$body$
LANGUAGE 'plpgsql';
-- +goose StatementEnd

--
-- Add `river_job.unique_key` and bring up an index on it.
--

-- These statements use `IF NOT EXISTS` to allow users with a `river_job` table
-- of non-trivial size to build the index `CONCURRENTLY` out of band of this
-- migration, then follow by completing the migration.
ALTER TABLE river.river_job
    ADD COLUMN IF NOT EXISTS unique_key bytea;

CREATE UNIQUE INDEX IF NOT EXISTS river_job_kind_unique_key_idx ON river.river_job (kind, unique_key) WHERE unique_key IS NOT NULL;

--
-- Create `river_client` and derivative.
--
-- This feature hasn't quite yet been implemented, but we're taking advantage of
-- the migration to add the schema early so that we can add it later without an
-- additional migration.
--

CREATE UNLOGGED TABLE river.river_client (
    id text PRIMARY KEY NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    metadata jsonb NOT NULL DEFAULT '{}',
    paused_at timestamptz,
    updated_at timestamptz NOT NULL,
    CONSTRAINT name_length CHECK (char_length(id) > 0 AND char_length(id) < 128)
);

-- Differs from `river_queue` in that it tracks the queue state for a particular
-- active client.
CREATE UNLOGGED TABLE river.river_client_queue (
    river_client_id text NOT NULL REFERENCES river.river_client (id) ON DELETE CASCADE,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    max_workers bigint NOT NULL DEFAULT 0,
    metadata jsonb NOT NULL DEFAULT '{}',
    num_jobs_completed bigint NOT NULL DEFAULT 0,
    num_jobs_running bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (river_client_id, name),
    CONSTRAINT name_length CHECK (char_length(name) > 0 AND char_length(name) < 128),
    CONSTRAINT num_jobs_completed_zero_or_positive CHECK (num_jobs_completed >= 0),
    CONSTRAINT num_jobs_running_zero_or_positive CHECK (num_jobs_running >= 0)
);

-- River 006_bulk_unique.up.sql
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION river.river_job_state_in_bitmask(bitmask BIT(8), state river.river_job_state)
RETURNS boolean
LANGUAGE SQL
IMMUTABLE
AS $$
    SELECT CASE state
        WHEN 'available' THEN get_bit(bitmask, 7)
        WHEN 'cancelled' THEN get_bit(bitmask, 6)
        WHEN 'completed' THEN get_bit(bitmask, 5)
        WHEN 'discarded' THEN get_bit(bitmask, 4)
        WHEN 'pending'   THEN get_bit(bitmask, 3)
        WHEN 'retryable' THEN get_bit(bitmask, 2)
        WHEN 'running'   THEN get_bit(bitmask, 1)
        WHEN 'scheduled' THEN get_bit(bitmask, 0)
        ELSE 0
    END = 1;
$$;
-- +goose StatementEnd

--
-- Add `river_job.unique_states` and bring up an index on it.
--
-- This column may exist already if users manually created the column and index
-- as instructed in the changelog so the index could be created `CONCURRENTLY`.
--
ALTER TABLE river.river_job ADD COLUMN IF NOT EXISTS unique_states BIT(8);

-- This statement uses `IF NOT EXISTS` to allow users with a `river_job` table
-- of non-trivial size to build the index `CONCURRENTLY` out of band of this
-- migration, then follow by completing the migration.
CREATE UNIQUE INDEX IF NOT EXISTS river_job_unique_idx ON river.river_job (unique_key)
    WHERE unique_key IS NOT NULL
      AND unique_states IS NOT NULL
      AND river.river_job_state_in_bitmask(unique_states, state);

-- Remove the old unique index. Users who are actively using the unique jobs
-- feature and who wish to avoid deploy downtime may want od drop this in a
-- subsequent migration once all jobs using the old unique system have been
-- completed (i.e. no more rows with non-null unique_key and null
-- unique_states).
DROP INDEX river.river_job_kind_unique_key_idx;


-- River 007_notification_outbox_sqlite_jsonb_and_sql_cleanup.up.sql
--
-- Notification outbox.
--

CREATE TABLE river.river_notification (
    id bigserial PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    payload text NOT NULL,
    topic text NOT NULL,
    CONSTRAINT topic_length CHECK (length(topic) > 0 AND length(topic) < 128)
);

CREATE INDEX river_notification_created_at_idx ON river.river_notification (created_at);
CREATE INDEX river_notification_topic_id_idx ON river.river_notification (topic, id);

--
-- SQLite JSONB conversion.
--
-- No-op. PostgreSQL already stores River JSON columns as jsonb.

--
-- SQL cleanup.
--

--
-- Drop unused tables `river_client` and `river_client_queue`.
--

DROP TABLE river.river_client_queue;
DROP TABLE river.river_client;

--
-- Adds `DEFAULT 25` to `river_job.max_attempts`.
--

ALTER TABLE river.river_job
    ALTER COLUMN max_attempts SET DEFAULT 25;

--
-- Changes `river_queue.updated_at` to have a default of `CURRENT_TIMESTAMP`.
--

ALTER TABLE river.river_queue
    ALTER COLUMN updated_at SET DEFAULT CURRENT_TIMESTAMP;


-- River 008_prevent_job_id_reuse.up.sql
-- No-op. Postgres sequences already prevent automatically generated job IDs
-- from being reused.
SELECT 1;

INSERT INTO river.river_migration (line, version) VALUES ('main', 1), ('main', 2), ('main', 3), ('main', 4), ('main', 5), ('main', 6), ('main', 7), ('main', 8);
