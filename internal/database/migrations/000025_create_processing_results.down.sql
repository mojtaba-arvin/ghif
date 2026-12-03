DROP TABLE IF EXISTS processing_result_access_events;
DROP TRIGGER IF EXISTS processing_results_no_update ON processing_results;
DROP FUNCTION IF EXISTS prevent_processing_result_update();
DROP TABLE IF EXISTS processing_results;
