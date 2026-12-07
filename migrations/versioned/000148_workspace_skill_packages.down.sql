DROP TRIGGER IF EXISTS cleanup_skill_packages_on_package_soft_delete ON tenant_skill_catalog;
DROP TRIGGER IF EXISTS cleanup_skill_packages_on_document_soft_delete ON knowledges;
DROP TRIGGER IF EXISTS cleanup_skill_packages_on_knowledge_base_delete ON knowledge_bases;
DROP TRIGGER IF EXISTS cleanup_skill_packages_on_knowledge_base_soft_delete ON knowledge_bases;

DROP FUNCTION IF EXISTS cleanup_deleted_skill_package();
DROP FUNCTION IF EXISTS cleanup_document_skill_packages();
DROP FUNCTION IF EXISTS cleanup_knowledge_base_skill_packages();

DROP TABLE IF EXISTS document_skill_packages;
DROP TABLE IF EXISTS knowledge_base_skill_packages;
