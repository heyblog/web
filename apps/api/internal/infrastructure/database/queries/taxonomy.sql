-- name: LockTaxonomy :exec
SELECT pg_advisory_xact_lock(74821953);

-- name: ListManagedTags :many
SELECT * FROM taxonomy.tags ORDER BY id;

-- name: ListManagedCascades :many
SELECT * FROM taxonomy.tag_cascades ORDER BY id;

-- name: GetCanonicalTag :one
SELECT t.* FROM taxonomy.tags t
WHERE t.id=$1 OR t.id=(SELECT a.tag_id FROM taxonomy.tag_identity_aliases a WHERE a.alias_kind='TAG' AND a.alias_id=$1);

-- name: GetCanonicalCascade :one
WITH RECURSIVE chain AS (
 SELECT t.* FROM taxonomy.tag_cascades t WHERE t.id=$1
 UNION ALL SELECT c.* FROM taxonomy.tag_cascades c JOIN chain prior ON c.id=prior.merged_into_id
) SELECT * FROM chain WHERE merged_into_id IS NULL;

-- name: CreateManagedTag :one
INSERT INTO taxonomy.tags(name,description)
VALUES(sqlc.arg(name),sqlc.arg(description)) RETURNING *;

-- name: UpdateManagedTag :exec
UPDATE taxonomy.tags SET name=$2,description=$3,is_enabled=$4 WHERE id=$1;

-- name: DeleteManagedTag :exec
DELETE FROM taxonomy.tags WHERE id=$1;

-- name: ReadableSiteCascades :many
SELECT c.*, p.name AS level1_name,p.description AS level1_description,
 s.name AS level2_name,s.description AS level2_description
FROM taxonomy.tag_cascades c JOIN taxonomy.tags p ON p.id=c.level1_tag_id JOIN taxonomy.tags s ON s.id=c.level2_tag_id
WHERE c.scope='SITE' AND c.merged_into_id IS NULL ORDER BY c.sort_order,c.id;

-- name: EnableCanonicalTag :exec
UPDATE taxonomy.tags SET is_enabled=true WHERE id=$1;

-- name: ListProtectedTagIDs :many
SELECT tag_id FROM taxonomy.tag_identity_aliases
WHERE alias_kind='TAG' AND system_key='other';

-- name: GetHistoricalTagLabel :one
SELECT t.* FROM taxonomy.tags t JOIN taxonomy.tag_identity_aliases a ON a.tag_id=t.id
WHERE a.alias_kind='LABEL' AND a.alias_id=$1;
