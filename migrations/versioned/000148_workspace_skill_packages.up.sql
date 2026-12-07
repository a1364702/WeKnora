CREATE TABLE knowledge_base_skill_packages (
    knowledge_base_id VARCHAR(36) NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    skill_package_id VARCHAR(36) NOT NULL REFERENCES tenant_skill_catalog(id) ON DELETE CASCADE,
    PRIMARY KEY (knowledge_base_id, skill_package_id)
);

CREATE INDEX idx_knowledge_base_skill_packages_package
    ON knowledge_base_skill_packages (skill_package_id, knowledge_base_id);

CREATE TABLE document_skill_packages (
    document_id VARCHAR(36) NOT NULL REFERENCES knowledges(id) ON DELETE CASCADE,
    skill_package_id VARCHAR(36) NOT NULL REFERENCES tenant_skill_catalog(id) ON DELETE CASCADE,
    source VARCHAR(8) NOT NULL CHECK (source IN ('manual', 'markdown')),
    PRIMARY KEY (document_id, skill_package_id, source)
);

CREATE INDEX idx_document_skill_packages_package
    ON document_skill_packages (skill_package_id, document_id);

CREATE FUNCTION cleanup_knowledge_base_skill_packages() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM knowledge_base_skill_packages WHERE knowledge_base_id = OLD.id;
    DELETE FROM document_skill_packages WHERE document_id IN (
        SELECT id FROM knowledges WHERE knowledge_base_id = OLD.id
    );
    RETURN NULL;
END;
$$;

CREATE TRIGGER cleanup_skill_packages_on_knowledge_base_soft_delete
AFTER UPDATE OF deleted_at ON knowledge_bases
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION cleanup_knowledge_base_skill_packages();

CREATE TRIGGER cleanup_skill_packages_on_knowledge_base_delete
AFTER DELETE ON knowledge_bases
FOR EACH ROW EXECUTE FUNCTION cleanup_knowledge_base_skill_packages();

CREATE FUNCTION cleanup_document_skill_packages() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM document_skill_packages WHERE document_id = OLD.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER cleanup_skill_packages_on_document_soft_delete
AFTER UPDATE OF deleted_at ON knowledges
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION cleanup_document_skill_packages();

CREATE FUNCTION cleanup_deleted_skill_package() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM knowledge_base_skill_packages WHERE skill_package_id = OLD.id;
    DELETE FROM document_skill_packages WHERE skill_package_id = OLD.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER cleanup_skill_packages_on_package_soft_delete
AFTER UPDATE OF deleted_at ON tenant_skill_catalog
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION cleanup_deleted_skill_package();
